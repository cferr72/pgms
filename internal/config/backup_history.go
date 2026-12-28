package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/radix29/gokit/fileutil"
)

// backup_history.go holds the dumps pgMS ran (P13.6): PostgreSQL keeps no
// server-side history of pg_dump runs — msdb's backupset has no counterpart
// — so pgMS records each backup that succeeded, on this machine, where
// Restore Database's History, View Backup History and Database Properties
// read it.
//
// The mechanism is gossms's tracked.go (1613e24866d7): a file of its own
// beside config.json, an unreadable one write-protected, this process's
// unsaved records replayed onto the file as it is now under its lock, so two
// instances keep each other's.

// backupHistoryFileName is the file, beside config.json.
const backupHistoryFileName = "backup_history.json"

// MaxBackupHistory caps the records kept, the oldest dropped first: the file
// is read whole by every History list.
const MaxBackupHistory = 1000

// Backup kinds: a database's pg_dump, or the cluster's globals by
// pg_dumpall.
const (
	BackupKindDatabase = "database"
	BackupKindGlobals  = "globals"
)

// BackupRecord is one backup pgMS ran to completion.
type BackupRecord struct {
	// Server is the cluster's key (InstanceKey of the host and port the
	// connection resolved to); ServerLabel its display form, "host[:port]".
	Server      string `json:"server"`
	ServerLabel string `json:"server_label,omitempty"`
	// SystemID is the cluster's system identifier, in decimal; "" when the
	// role could not read it and in a record older than the field.
	SystemID string `json:"system_id,omitempty"`
	// Database is the database dumped; "" for globals.
	Database string `json:"database,omitempty"`
	// User is the role the tool connected as.
	User string `json:"user,omitempty"`
	// Kind is BackupKindDatabase or BackupKindGlobals.
	Kind string `json:"kind"`
	// Format is the format's name ("custom", "directory", "tar", "plain");
	// Contents what it holds ("schema and data", "roles and tablespaces", …),
	// ending in ", partial" for part of the database.
	Format   string `json:"format"`
	Contents string `json:"contents,omitempty"`
	// Path is the file or directory written, absolute.
	Path string `json:"path"`
	// Bytes is the size written.
	Bytes int64 `json:"bytes"`
	// Started and Finished bound the run.
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	// Client is the tool and its version ("pg_dump 18.7").
	Client string `json:"client,omitempty"`
}

// Cluster names the cluster a connection reached, to find its backups by.
type Cluster struct {
	// Key is InstanceKey of the host and port connected to.
	Key string
	// SystemID is the system identifier, in decimal, "" when unknown. A
	// standby or another physical copy has its original's.
	SystemID string
}

// Of reports whether the backup is in c's history: taken from the same system
// identifier, whatever address reached it, or at the same address. The
// address alone is enough because an older record has no identifier, and
// pg_upgrade gives a server a new one.
func (r BackupRecord) Of(c Cluster) bool {
	return r.Server == c.Key || (r.SystemID != "" && r.SystemID == c.SystemID)
}

// Origin is where the backup was taken when that is not c's own address — the
// same server by another name, or a copy of it — and "" when it is.
func (r BackupRecord) Origin(c Cluster) string {
	switch {
	case r.Server == c.Key:
		return ""
	case r.ServerLabel != "":
		return r.ServerLabel
	}
	return r.Server
}

// Restorable reports whether pg_restore reads the record's output: an
// archive of a database, not a plain script nor globals.
func (r BackupRecord) Restorable() bool {
	return r.Kind == BackupKindDatabase && r.Format != "plain"
}

// BackupHistory is the recorded backups, oldest first. Safe for concurrent
// use (a backup's goroutine records, the UI reads).
type BackupHistory struct {
	// mu guards everything below and is never held across file work, as
	// TrackedQueries' (gossms).
	mu sync.Mutex
	// saveMu runs one Save at a time: each drops the pending records it
	// wrote, by position.
	saveMu sync.Mutex

	path    string
	records []BackupRecord

	// unreadable is the error Load hit on an existing file; it write-protects
	// the history, as Config.unreadable does.
	unreadable error

	// problem is why records is not all the file held (Problem).
	problem error

	// pending is this process's unsaved records, which Save appends to the
	// file as it is now.
	pending []BackupRecord
}

// backupHistoryFile is the on-disk shape; a named field so the format can
// grow without breaking older files.
type backupHistoryFile struct {
	Backups []BackupRecord `json:"backups"`
}

var (
	backupHistoryOnce sync.Once
	backupHistorySet  *BackupHistory
)

// Backups returns the process-wide history, loaded on first use.
func Backups() *BackupHistory {
	backupHistoryOnce.Do(func() {
		backupHistorySet = LoadBackupHistoryFrom(filepath.Join(filepath.Dir(configPath()), backupHistoryFileName))
	})
	return backupHistorySet
}

// UseBackupHistory replaces the process-wide history, so tests can use a
// temp directory instead of the user's file.
func UseBackupHistory(h *BackupHistory) {
	backupHistoryOnce.Do(func() {}) // so a later Backups() does not load over it
	backupHistorySet = h
}

// LoadBackupHistoryFrom reads one history file. Exported for tests.
func LoadBackupHistoryFrom(path string) *BackupHistory {
	h := &BackupHistory{path: path}
	recs, problem, err := readBackupHistoryFile(path)
	if err != nil {
		log.Printf("backup history: %s exists but could not be read (%v); "+
			"starting with none and refusing to overwrite it", path, err)
		h.unreadable, h.problem = err, err
		return h
	}
	h.records, h.problem = recs, problem
	return h
}

// readBackupHistoryFile reads path's records, oldest first. A missing file
// is an empty history; one that doesn't parse is kept aside
// (fileutil.KeepCorrupt) and is empty too — a wrongly typed value loses
// only its record; problem then says so. An unreadable file is an error, as
// is an unparseable one that can't be kept aside.
func readBackupHistoryFile(path string) (recs []BackupRecord, problem, err error) {
	data, err := fileutil.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var f backupHistoryFile
	err = json.Unmarshal(data, &f)
	if err != nil {
		kept, kerr := keepCorrupt(path, data, time.Now())
		if kerr != nil {
			return nil, nil, fmt.Errorf("%s did not parse (%v) and could not be kept aside: %w", path, err, kerr)
		}
		problem = fmt.Errorf("%s did not parse (%v); kept as %s", path, err, kept)
		if !isTypeError(err) {
			log.Printf("backup history: %s did not parse (%v); kept as %s", path, err, kept)
			return nil, problem, nil
		}
		log.Printf("backup history: %s has a wrongly typed value (%v); "+
			"skipping it, the rest loaded; original kept as %s", path, err, kept)
	}
	// A record that lost what names it (a wrongly typed value, an older
	// file) cannot be listed or restored from.
	return slices.DeleteFunc(f.Backups, func(r BackupRecord) bool {
		return r.Server == "" || r.Path == "" || r.Kind == ""
	}), problem, nil
}

// capped keeps the newest MaxBackupHistory records.
func capped(recs []BackupRecord) []BackupRecord {
	if n := len(recs) - MaxBackupHistory; n > 0 {
		return slices.Clone(recs[n:])
	}
	return recs
}

// Record adds a backup in memory; Save writes it, off the UI goroutine.
func (h *BackupHistory) Record(r BackupRecord) error {
	if h == nil {
		return errors.New("backup history: none loaded")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = capped(append(h.records, r))
	h.pending = append(h.pending, r)
	return nil
}

// Problem is why the records are not all the file held — it could not be read,
// or not parsed whole — and nil when they are. A Save that writes the file
// ends it.
func (h *BackupHistory) Problem() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.problem
}

// All returns a copy of every record, newest first.
func (h *BackupHistory) All() []BackupRecord {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := slices.Clone(h.records)
	slices.Reverse(out)
	return out
}

// For returns one database's records on one cluster (BackupRecord.Of), newest
// first; kind BackupKindGlobals with database "" is the cluster's globals.
func (h *BackupHistory) For(c Cluster, kind, database string) []BackupRecord {
	return slices.DeleteFunc(h.All(), func(r BackupRecord) bool {
		return !r.Of(c) || r.Kind != kind || r.Database != database
	})
}

// LastDir is the folder of the newest record of kind, "" when there is none:
// where the next generated destination goes.
func (h *BackupHistory) LastDir(kind string) string {
	for _, r := range h.All() {
		if r.Kind == kind {
			return filepath.Dir(r.Path)
		}
	}
	return ""
}

// Save writes the file, refusing to overwrite one that couldn't be read (see
// unreadable). It re-reads the file, appends this process's unsaved records,
// then adopts the result, keeping records another instance saved. A Record
// made during the write stays pending.
func (h *BackupHistory) Save() error {
	if h == nil {
		return errors.New("backup history: none loaded")
	}
	h.saveMu.Lock()
	defer h.saveMu.Unlock()
	h.mu.Lock()
	unreadable, recs := h.unreadable, slices.Clone(h.pending)
	h.mu.Unlock()
	if unreadable != nil {
		return fmt.Errorf("backup history: not saving over %s — it could not be read at startup: %w",
			h.path, unreadable)
	}
	if err := os.MkdirAll(filepath.Dir(h.path), 0o700); err != nil {
		return err
	}
	var all []BackupRecord
	// Locked from the re-read to the write, as Config.Save.
	err := fileutil.WithLock(h.path, func() error {
		cur, _, err := readBackupHistoryFile(h.path)
		if err != nil {
			return fmt.Errorf("backup history: not saving over %s — it could not be re-read: %w", h.path, err)
		}
		all = capped(append(cur, recs...))
		data, err := json.MarshalIndent(backupHistoryFile{Backups: all}, "", "  ")
		if err != nil {
			return err
		}
		// 0600: the paths and database names are the user's own business.
		return fileutil.WriteAtomic(h.path, append(data, '\n'), 0o600)
	})
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	later := slices.Clone(h.pending[len(recs):])
	h.records = capped(append(all, later...))
	h.pending = later
	h.problem = nil
	return nil
}
