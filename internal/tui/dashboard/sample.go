package dashboard

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/containers"
	"github.com/radix29/tuikit/core"
)

// DrawSample renders the Sample dashboard into r: History's four sections
// showing the current sample. Numbers better read as figures sit in the
// section bars as KPIs.
//
// r is normally a canvas of SampleCanvasW × SampleCanvasH. It returns no hits:
// every bar carries its value, so a click has nothing to add.
func DrawSample(s tcell.Screen, r core.Rect, v SampleView) []charts.PlotHit {
	return sampleSections(v).Draw(s, r)
}

func sampleSections(v SampleView) containers.ChartSections {
	activity := []charts.KPI{kpi("Sessions", v.Sessions), kpi("Blocked", v.Blocked)}
	if v.Hidden != "" {
		activity = append(activity, kpi("Hidden", v.Hidden))
	}
	activity = append(activity, kpi("TPS", v.TPS), kpi("Temp MB/sec", v.TempMB))
	hit, latency := v.CacheHit, v.IOLatency
	if hit.Scale.IsZero() {
		hit.Scale = cacheHitScale
	}
	if latency.Scale.IsZero() {
		latency.Scale = latencyScale
	}
	return containers.ChartSections{
		Header: headerBar(v.Header), HeaderRows: sampleHeaderH,
		Sections: []containers.ChartSection{
			{
				Title: "SERVER ACTIVITY", BodyRows: sampleActivityBodyH, KPIs: activity,
				Panels: []charts.Panel{
					barPanel("SESSIONS", v.SessionStates),
					barPanel("TRANSACTIONS/SEC", v.Transactions),
					barPanel("CACHE HIT %", hit),
					barPanel("TUPLES/SEC", v.Tuples),
				},
			},
			{
				Title: "WAITS", BodyRows: sampleWaitsBodyH,
				KPIs: []charts.KPI{kpi("Active Sessions", v.Load), kpi("CPU % of Active", v.CPUPct)},
				Panels: []charts.Panel{
					// One labelled column per category: the categories are
					// fixed, so the panel keeps its shape whatever the server
					// is doing.
					{Title: "ACTIVE SESSIONS BY WAIT TYPE", Content: charts.VBarChart{
						Bars: v.Waits.Bars, Scale: v.Waits.Scale, ShowLabels: true,
					}.Draw},
					labelledBarPanel("TOP WAIT EVENTS", v.WaitEvents),
				},
			},
			{
				Title: "DATA I/O", BodyRows: sampleBodyH,
				KPIs: []charts.KPI{kpi("Read MB/sec", v.ReadMB), kpi("Write MB/sec", v.WriteMB)},
				Panels: []charts.Panel{
					barPanel("THROUGHPUT MB/SEC", v.IOThroughput),
					barPanel("LATENCY EST: MAY UNDERESTIMATE", latency),
					labelledBarPanel("BLOCKS READ/SEC BY DATABASE", v.DatabaseReads),
				},
			},
			{
				Title: "CHECKPOINTS / WAL", BodyRows: sampleBodyH,
				KPIs: []charts.KPI{
					kpi("Timed Checkpoints", v.TimedCheckpoints), kpi("Requested", v.RequestedCheckpoints), kpi("WAL MB/sec", v.WALMB),
				},
				Panels: []charts.Panel{
					barPanel("BUFFERS WRITTEN/SEC", v.BuffersWritten),
					barPanel("WAL RECORDS/SEC", v.WAL),
					barPanel("WAL WRITES / SYNCS", v.WALWrites),
				},
			},
		},
	}
}
