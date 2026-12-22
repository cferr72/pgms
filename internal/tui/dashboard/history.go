package dashboard

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/containers"
	"github.com/radix29/tuikit/core"
)

// Fixed scales for panels with a known range. Latency history auto-scales;
// the Sample latency bars retain their fixed reference scale.
var (
	cacheHitScale = charts.Scale{Min: 0, Max: 100}
	latencyScale  = charts.Scale{Min: 0, Max: 50} // milliseconds
)

// IOTimingOffNote is what the latency panels say when track_io_timing is off.
const IOTimingOffNote = "track_io_timing is off"

// IOLatencyUnavailableNote is used when the interval straddles a statistics reset or timing change.
const IOLatencyUnavailableNote = "latency unavailable for this interval"

// DrawHistory renders the History dashboard into r, top to bottom: server
// activity, waits, data I/O, checkpoints and WAL. Each section is a title bar
// plus a row of panels; waits is full width since wait patterns need
// horizontal history.
//
// r is normally HistoryCanvasW × HistoryCanvasH. containers.ChartSections owns
// stacking, clipping and which panel a narrow section keeps, so a caller
// scrolls a viewport rather than shrinking the rect. The returned hits are the
// plots as drawn, in r's coordinates.
func DrawHistory(s tcell.Screen, r core.Rect, v HistoryView) []charts.PlotHit {
	return historySections(v).Draw(s, r)
}

func historySections(v HistoryView) containers.ChartSections {
	overlaid := func(title string, series []charts.Series, scale charts.Scale) charts.Panel {
		return charts.Panel{Title: title, Plot: charts.HistoryChart{
			Series: series, Scale: scale, TimeLabel: v.Header.SampleTime, Interval: v.Interval,
		}.DrawHit}
	}
	stacked := func(title string, series []charts.Series, legendRows int) charts.Panel {
		return charts.Panel{Title: title, Plot: charts.StackedHistoryChart{
			Series: series, TimeLabel: v.Header.SampleTime, Interval: v.Interval, LegendRows: legendRows,
		}.DrawHit}
	}
	auto := charts.Scale{}
	return containers.ChartSections{
		Header: headerBar(v.Header), HeaderRows: historyHeaderH,
		Sections: []containers.ChartSection{
			{
				Title: "SERVER ACTIVITY", BodyRows: historyBodyH, KPIs: v.ActivityKPIs,
				Panels: []charts.Panel{
					// Stacked: the column height is every client session, the
					// split how many are working. Two legend rows: four states
					// do not fit one at this width.
					stacked("SESSIONS", v.Sessions, 2),
					stacked("TRANSACTIONS/SEC", v.Transactions, 0),
					overlaid("CACHE HIT %", v.CacheHit, cacheHitScale),
					overlaid("TUPLES/SEC", v.Tuples, auto),
					overlaid("TEMP FILES MB/SEC", v.TempFiles, auto),
				},
			},
			{
				Title: "WAITS", BodyRows: historyBodyH, KPIs: v.WaitsKPIs,
				Panels: []charts.Panel{stacked("ACTIVE SESSIONS BY WAIT TYPE", v.Waits, 1)},
			},
			{
				Title: "DATA I/O", BodyRows: historyBodyH, KPIs: v.IOKPIs,
				Panels: []charts.Panel{
					overlaid("THROUGHPUT MB/SEC", v.IOThroughput, auto),
					overlaid("LATENCY EST: MAY UNDERESTIMATE", v.IOLatency, auto),
					overlaid("BLOCK LOOKUPS/SEC", v.BlockLookups, auto),
				},
			},
			{
				Title: "CHECKPOINTS / WAL", BodyRows: historyBodyH, KPIs: v.CheckpointKPIs,
				Panels: []charts.Panel{
					// Stacked: the height is every buffer written out, the split
					// who wrote it; backends writing their own means neither
					// writer kept up.
					stacked("BUFFERS WRITTEN/SEC", v.BuffersWritten, 0),
					overlaid("WAL MB/SEC", v.WAL, auto),
					overlaid("WAL WRITES / SYNCS", v.WALWrites, auto),
				},
			},
		},
	}
}
