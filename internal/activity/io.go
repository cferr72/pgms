package activity

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
)

// IOActivity is I/O between two reads: throughput, operations and latency.
// Latencies are estimates from observed times and counts; NaN means unavailable.
type IOActivity struct {
	// BackendType and Object are pg_stat_io's ("client backend",
	// "relation"), all contexts summed; empty for a total.
	BackendType, Object string

	ReadMBSec, WriteMBSec, ExtendMBSec float64
	// HitsSec are the lookups shared buffers answered; EvictionsSec the
	// buffers evicted to make room; WritebacksSec the kernel writeback
	// requests; FsyncsSec the fsync calls made by the process itself.
	HitsSec, EvictionsSec, WritebacksSec, FsyncsSec float64

	MsPerRead, MsPerWrite float64

	// reads, writes and the times behind the latencies, summed before the
	// division so a total weighs each row by its operations.
	reads, writes, readMs, writeMs float64
}

// Label is the process kind, and the object when it is not a table's or an
// index's ("client backend (temp relation)").
func (a IOActivity) Label() string {
	if a.Object == "" || a.Object == "relation" {
		return a.BackendType
	}
	return a.BackendType + " (" + a.Object + ")"
}

// add sums o into a; the latencies are finish's.
func (a *IOActivity) add(o IOActivity) {
	a.ReadMBSec += o.ReadMBSec
	a.WriteMBSec += o.WriteMBSec
	a.ExtendMBSec += o.ExtendMBSec
	a.HitsSec += o.HitsSec
	a.EvictionsSec += o.EvictionsSec
	a.WritebacksSec += o.WritebacksSec
	a.FsyncsSec += o.FsyncsSec
	a.reads += o.reads
	a.writes += o.writes
	a.readMs += o.readMs
	a.writeMs += o.writeMs
}

// finish computes the latencies from the summed operations and times.
func (a *IOActivity) finish() {
	a.MsPerRead, a.MsPerWrite = math.NaN(), math.NaN()
	if a.reads > 0 {
		a.MsPerRead = a.readMs / a.reads
	}
	if a.writes > 0 {
		a.MsPerWrite = a.writeMs / a.writes
	}
}

// walObject is pg_stat_io's object for WAL (18): its rows are WALActivity's,
// not the data I/O total's.
const walObject = "wal"

// ioKey identifies a pg_stat_io row across reads.
type ioKey struct {
	backendType, object, context string
}

// ioDeltas turns two reads of pg_stat_io (16+) into I/O by process kind and
// object, the data total (every object but WAL), and the WAL rows' writes
// and fsyncs per second (18; zero before, which pg_stat_wal answers). A row
// absent from prev, or reset in between, contributes nothing. perKind is in
// process-kind then object order.
func ioDeltas(prev, cur []*pgmo.IOStats) (perKind []IOActivity, data IOActivity, walWritesSec, walFsyncsSec float64) {
	old := make(map[ioKey]*pgmo.IOStats, len(prev))
	for _, p := range prev {
		old[ioKey{p.BackendType, p.Object, p.Context}] = p
	}
	type kindKey struct{ backendType, object string }
	byKind := map[kindKey]*IOActivity{}
	invalidRead, invalidWrite := map[kindKey]bool{}, map[kindKey]bool{}
	epochsStable := ioEpochsStable(prev, cur)
	readValid, writeValid := epochsStable, epochsStable
	for _, c := range cur {
		p, ok := old[ioKey{c.BackendType, c.Object, c.Context}]
		if !ok || !sameEpoch(p.StatsReset, c.StatsReset) {
			continue
		}
		k := kindKey{c.BackendType, c.Object}
		secs := elapsed(p.SampledAt, c.SampledAt)
		if secs <= 0 {
			invalidRead[k], invalidWrite[k] = true, true
			if c.Object != walObject {
				readValid, writeValid = false, false
			}
			continue
		}
		if c.Reads < p.Reads || c.ReadTime < p.ReadTime || (c.Reads == p.Reads && c.ReadTime > p.ReadTime) {
			invalidRead[k] = true
		}
		if c.Writes < p.Writes || c.WriteTime < p.WriteTime || (c.Writes == p.Writes && c.WriteTime > p.WriteTime) {
			invalidWrite[k] = true
		}
		if c.Object != walObject {
			if c.Reads < p.Reads || c.ReadTime < p.ReadTime || (c.Reads == p.Reads && c.ReadTime > p.ReadTime) {
				readValid = false
			}
			if c.Writes < p.Writes || c.WriteTime < p.WriteTime || (c.Writes == p.Writes && c.WriteTime > p.WriteTime) {
				writeValid = false
			}
		}
		rate := func(a, b int64) float64 { return delta(a, b) / secs }
		row := IOActivity{
			ReadMBSec:     rate(p.ReadBytes, c.ReadBytes) / bytesPerMB,
			WriteMBSec:    rate(p.WriteBytes, c.WriteBytes) / bytesPerMB,
			ExtendMBSec:   rate(p.ExtendBytes, c.ExtendBytes) / bytesPerMB,
			HitsSec:       rate(p.Hits, c.Hits),
			EvictionsSec:  rate(p.Evictions, c.Evictions),
			WritebacksSec: rate(p.Writebacks, c.Writebacks),
			FsyncsSec:     rate(p.Fsyncs, c.Fsyncs),
			reads:         delta(p.Reads, c.Reads),
			writes:        delta(p.Writes, c.Writes),
			readMs:        durDelta(p.ReadTime, c.ReadTime),
			writeMs:       durDelta(p.WriteTime, c.WriteTime),
		}
		if c.Object == walObject {
			walWritesSec += row.writes / secs
			walFsyncsSec += row.FsyncsSec
		} else {
			data.add(row)
		}
		a, ok := byKind[k]
		if !ok {
			a = &IOActivity{BackendType: c.BackendType, Object: c.Object}
			byKind[k] = a
		}
		a.add(row)
	}
	for k, a := range byKind {
		a.finish()
		if !epochsStable || invalidRead[k] {
			a.MsPerRead = math.NaN()
		}
		if !epochsStable || invalidWrite[k] {
			a.MsPerWrite = math.NaN()
		}
		perKind = append(perKind, *a)
	}
	slices.SortFunc(perKind, func(a, b IOActivity) int {
		return cmp.Or(strings.Compare(a.BackendType, b.BackendType), strings.Compare(a.Object, b.Object))
	})
	data.finish()
	if !readValid {
		data.MsPerRead = math.NaN()
	}
	if !writeValid {
		data.MsPerWrite = math.NaN()
	}
	return perKind, data, walWritesSec, walFsyncsSec
}

// ioEpochsStable reports whether every pg_stat_io row contributing to either
// sample has a matching row in the other sample and stayed in the same reset
// epoch. Counters from rows reset in the interval cannot form a latency.
func ioEpochsStable(prev, cur []*pgmo.IOStats) bool {
	old := make(map[ioKey]*pgmo.IOStats, len(prev))
	for _, p := range prev {
		old[ioKey{p.BackendType, p.Object, p.Context}] = p
	}
	if len(old) != len(cur) {
		return false
	}
	for _, c := range cur {
		p, ok := old[ioKey{c.BackendType, c.Object, c.Context}]
		if !ok || !sameEpoch(p.StatsReset, c.StatsReset) {
			return false
		}
	}
	return true
}

// backendWritesSec is the shared buffers written per second by processes
// other than the checkpointer and the background writer — what
// pg_stat_bgwriter's buffers_backend counted before 17 — from pg_stat_io's
// data rows (16+): blocks, as bytes over the block size.
func backendWritesSec(prev, cur []*pgmo.IOStats, blockSize int64) float64 {
	if blockSize <= 0 {
		return 0
	}
	old := make(map[ioKey]*pgmo.IOStats, len(prev))
	for _, p := range prev {
		old[ioKey{p.BackendType, p.Object, p.Context}] = p
	}
	var sum float64
	for _, c := range cur {
		// Shared buffers only: a temp relation's are the backend's local ones.
		if c.Object != "relation" || c.BackendType == "checkpointer" || c.BackendType == "background writer" {
			continue
		}
		p, ok := old[ioKey{c.BackendType, c.Object, c.Context}]
		if !ok || !sameEpoch(p.StatsReset, c.StatsReset) {
			continue
		}
		if secs := elapsed(p.SampledAt, c.SampledAt); secs > 0 {
			sum += delta(p.WriteBytes, c.WriteBytes) / float64(blockSize) / secs
		}
	}
	return sum
}

// ioFromCounters is PostgreSQL 15's data I/O total, which has no pg_stat_io:
// reads, hits and read time from pg_stat_database (every database and the
// shared catalogs, summed); throughput writes from the background writer,
// checkpointer and backends. Write latency is unavailable because the timed
// writes and the backend buffer writes do not count the same population.
// Extends, evictions and writebacks are not counted there; FsyncsSec is the
// backends' own fsyncs only.
//
// pg_statio_* counts the same reads and hits per relation, in each database
// separately; the cluster's total is pg_stat_database's.
func ioFromCounters(prev, cur *Snapshot) IOActivity {
	var io IOActivity
	bs := float64(cur.BlockSize)
	writeLatencyValid := false
	readLatencyValid := len(prev.Databases) == len(cur.Databases)
	old := make(map[pgmo.OID]*pgmo.DatabaseStats, len(prev.Databases))
	for _, p := range prev.Databases {
		old[p.DatabaseOID] = p
	}
	for _, c := range cur.Databases {
		p, ok := old[c.DatabaseOID]
		if !ok || !sameEpoch(p.StatsReset, c.StatsReset) {
			writeLatencyValid = false
			readLatencyValid = false
			continue
		}
		if c.BlocksRead < p.BlocksRead || c.BlockReadTime < p.BlockReadTime || (c.BlocksRead == p.BlocksRead && c.BlockReadTime > p.BlockReadTime) {
			readLatencyValid = false
		}
		if c.BlockWriteTime < p.BlockWriteTime {
			writeLatencyValid = false
		}
		s := elapsed(p.SampledAt, c.SampledAt)
		if s <= 0 {
			writeLatencyValid = false
			readLatencyValid = false
			continue
		}
		reads := delta(p.BlocksRead, c.BlocksRead)
		io.reads += reads
		io.ReadMBSec += reads * bs / bytesPerMB / s
		io.HitsSec += delta(p.BlocksHit, c.BlocksHit) / s
		io.readMs += durDelta(p.BlockReadTime, c.BlockReadTime)
		io.writeMs += durDelta(p.BlockWriteTime, c.BlockWriteTime)
	}
	if len(old) != len(cur.Databases) {
		writeLatencyValid = false
	}
	pb, cb, pc, cc := prev.BgWriter, cur.BgWriter, prev.Checkpointer, cur.Checkpointer
	if pb != nil && cb != nil && pc != nil && cc != nil && sameEpoch(pb.StatsReset, cb.StatsReset) {
		if s := elapsed(pb.SampledAt, cb.SampledAt); s > 0 {
			// Before 17 the checkpointer's counters are pg_stat_bgwriter's
			// own, reset with it.
			backendWrites := delta(pb.BuffersBackend, cb.BuffersBackend)
			if cb.BuffersBackend < pb.BuffersBackend {
				writeLatencyValid = false
			}
			writes := delta(pb.BuffersClean, cb.BuffersClean) + backendWrites +
				delta(pc.BuffersWritten, cc.BuffersWritten)
			io.writes = backendWrites
			io.WriteMBSec = writes * bs / bytesPerMB / s
			io.FsyncsSec = delta(pb.BuffersBackendFsync, cb.BuffersBackendFsync) / s
		} else {
			writeLatencyValid = false
		}
	} else {
		writeLatencyValid = false
	}
	io.finish()
	if !readLatencyValid {
		io.MsPerRead = math.NaN()
	}
	if !writeLatencyValid || io.writes == 0 && io.writeMs > 0 {
		io.MsPerWrite = math.NaN()
	}
	return io
}
