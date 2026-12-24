package dashboard

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/core"
)

func TestMonitorHeaderParenthesizesServerDescription(t *testing.T) {
	for _, description := range []string{"PostgreSQL 18.1", ""} {
		t.Run(description, func(t *testing.T) {
			c := core.NewBuffer(130, 1)
			DrawMonitorHeader(c, c.Rect(), Header{
				Instance: "pg18", Version: description, SampleTime: "12:34:56 +01:00", Resolution: "15 min",
			})
			want := "pg18"
			if description != "" {
				want += " (" + description + ")"
			}
			row := c.Row(0)
			if !strings.HasPrefix(strings.TrimSpace(row), want+" ") || strings.Contains(row, "()") {
				t.Fatalf("want server description in parentheses without an empty suffix: %q", row)
			}
			if !strings.Contains(row, "Refresh time: 12:34:56 +01:00") || strings.Contains(row, "(15 min)") {
				t.Fatalf("server description disturbed the refresh timestamp: %q", row)
			}
		})
	}
}

func testSeries(label string, values ...float64) []charts.Series {
	return []charts.Series{{Label: label, Color: tcell.NewRGBColor(9, 9, 9), Values: values}}
}

func fullHistory() HistoryView {
	return HistoryView{
		Header:         Header{Instance: "pg18", SampleTime: "11:56:23", Resolution: "2 sec"},
		Sessions:       testSeries("Active", 1, 2, 3),
		Transactions:   testSeries("Commits/sec", 10, 20),
		CacheHit:       testSeries("Cache hit %", 99, 98),
		Tuples:         testSeries("Returned/sec", 100, 200),
		TempFiles:      testSeries("Temp MB/sec", 0, 1),
		Waits:          testSeries("CPU", 5, 6),
		IOThroughput:   testSeries("Read MB/sec", 3, 4),
		IOLatency:      testSeries("ms/Read", 2, 3),
		BlockLookups:   testSeries("Hits/sec", 900, 910),
		BuffersWritten: testSeries("Checkpoints", 40, 50),
		WAL:            testSeries("WAL MB/sec", 1, 0),
		WALWrites:      testSeries("Writes/sec", 7, 8),
	}
}

func renderHistory(v HistoryView) *core.Buffer {
	c := core.NewBuffer(HistoryCanvasW, HistoryCanvasH)
	DrawHistory(c, c.Rect(), v)
	return c
}

func rowsContain(rows []string, want string) bool {
	for _, r := range rows {
		if strings.Contains(r, want) {
			return true
		}
	}
	return false
}

func TestDrawHistoryDrawsEverySectionAndPanel(t *testing.T) {
	rows := renderHistory(fullHistory()).Rows()

	for _, want := range []string{
		"SERVER ACTIVITY", "SESSIONS", "TRANSACTIONS/SEC", "CACHE HIT %", "TUPLES/SEC", "TEMP FILES MB/SEC",
		"WAITS", "ACTIVE SESSIONS BY WAIT TYPE",
		"DATA I/O", "THROUGHPUT MB/SEC", "LATENCY EST", "BLOCK LOOKUPS/SEC",
		"CHECKPOINTS / WAL", "BUFFERS WRITTEN/SEC", "WAL MB/SEC", "WAL WRITES / SYNCS",
	} {
		if !rowsContain(rows, want) {
			t.Errorf("History dashboard is missing %q", want)
		}
	}
}

// The section bars have to land on fixed rows: the panel's scroll maths and
// its mouse hit-testing both assume this geometry.
func TestDrawHistorySectionGeometry(t *testing.T) {
	rows := renderHistory(fullHistory()).Rows()

	wantAt := map[int]string{
		0:  "pg18",            // header
		1:  "SERVER ACTIVITY", // first section bar
		16: "WAITS",
		31: "DATA I/O",
		46: "CHECKPOINTS / WAL",
	}
	for row, want := range wantAt {
		if !strings.Contains(rows[row], want) {
			t.Errorf("row %d = %q, want it to carry %q", row, rows[row], want)
		}
	}
	// The last section's body has to fit inside the canvas.
	if got := 46 + historySectionH; got > HistoryCanvasH {
		t.Errorf("sections end at row %d, past the %d-row canvas", got, HistoryCanvasH)
	}
}

func TestDrawHistoryHeaderShowsSampleTimeAndResolution(t *testing.T) {
	rows := renderHistory(fullHistory()).Rows()
	if !strings.Contains(rows[0], "11:56:23") || !strings.Contains(rows[0], "2 sec") {
		t.Errorf("header = %q, want the sample time and resolution", rows[0])
	}
}

// A paused collector must say so next to the timestamp: a frozen dashboard
// showing a plausible time is the one way this display can mislead.
func TestDrawHistoryHeaderMarksPaused(t *testing.T) {
	v := fullHistory()
	v.Header.Paused = true
	rows := renderHistory(v).Rows()
	if !strings.Contains(rows[0], "PAUSED") {
		t.Errorf("header = %q, want it to mark the collector paused", rows[0])
	}
}

func TestDrawHistoryStatusIsShownWithoutReplacingData(t *testing.T) {
	v := fullHistory()
	v.Header.Status = "collection failed: timeout"
	rows := renderHistory(v).Rows()

	if !rowsContain(rows, "collection failed") {
		t.Error("collector status is missing from the header")
	}
	if !rowsContain(rows, "ACTIVE SESSIONS BY WAIT TYPE") {
		t.Error("a status message replaced the dashboard instead of annotating it")
	}
}

// One unavailable metric blanks its own panel and nothing else.
func TestDrawHistoryEmptySeriesKeepOtherPanels(t *testing.T) {
	v := fullHistory()
	v.Waits = nil
	v.TempFiles = nil
	rows := renderHistory(v).Rows()

	for _, want := range []string{"ACTIVE SESSIONS BY WAIT TYPE", "TEMP FILES MB/SEC", "DATA I/O", "WAL MB/SEC"} {
		if !rowsContain(rows, want) {
			t.Errorf("missing %q after emptying two series", want)
		}
	}
}

func TestDrawHistoryEmptyViewDrawsChrome(t *testing.T) {
	c := core.NewBuffer(HistoryCanvasW, HistoryCanvasH)
	DrawHistory(c, c.Rect(), HistoryView{})

	if !rowsContain(c.Rows(), "ACTIVE SESSIONS BY WAIT TYPE") {
		t.Error("an empty view drew no sections at all")
	}
}

func TestDrawHistoryLatencyEstimate(t *testing.T) {
	v := fullHistory()
	v.IOTimingOff = true
	if !rowsContain(renderHistory(v).Rows(), "LATENCY EST") {
		t.Error("missing estimate label")
	}
}

// A dashboard drawn into a sub-rect must stay inside it — the panel draws
// into a canvas it shares with nothing, but the same rule keeps a future
// caller from having its surroundings overwritten.
func TestDrawHistoryStaysInsideItsRect(t *testing.T) {
	c := core.NewBuffer(HistoryCanvasW, HistoryCanvasH)
	DrawHistory(c, core.Rect{X: 4, Y: 3, W: 100, H: 30}, fullHistory())

	rows := c.Rows()
	for y := range 3 {
		if strings.TrimSpace(rows[y]) != "" {
			t.Errorf("row %d above the rect was written: %q", y, rows[y])
		}
	}
	for y := 33; y < len(rows); y++ {
		if strings.TrimSpace(rows[y]) != "" {
			t.Errorf("row %d below the rect was written: %q", y, rows[y])
		}
	}
	for y := 3; y < 33; y++ {
		if strings.TrimSpace(rows[y][:4]) != "" {
			t.Errorf("row %d wrote left of the rect: %q", y, rows[y][:8])
		}
	}
}

func TestDrawHistoryTinyRect(t *testing.T) {
	c := core.NewBuffer(40, 6)
	DrawHistory(c, c.Rect(), fullHistory())

	if !rowsContain(c.Rows(), "SERVER ACTIVITY") {
		t.Error("a short rect should still draw the sections that fit")
	}
}

func fullSample() SampleView {
	bars := []charts.Bar{{Label: "Commits/sec", Short: "Com", Value: 10, Color: tcell.NewRGBColor(9, 9, 9)}}
	return SampleView{
		Header:               Header{Instance: "pg18", SampleTime: "11:56:23"},
		Sessions:             "151",
		Blocked:              "9",
		TPS:                  "1234",
		TempMB:               "0",
		SessionStates:        BarPanel{Bars: bars},
		Transactions:         BarPanel{Bars: bars},
		CacheHit:             BarPanel{Bars: bars},
		Tuples:               BarPanel{Bars: bars},
		Load:                 "4",
		CPUPct:               "75",
		Waits:                BarPanel{Bars: bars},
		WaitEvents:           BarPanel{Bars: bars},
		ReadMB:               "12.5",
		WriteMB:              "3.1",
		IOThroughput:         BarPanel{Bars: bars},
		IOLatency:            BarPanel{Bars: bars},
		DatabaseReads:        BarPanel{Bars: bars},
		TimedCheckpoints:     "6",
		RequestedCheckpoints: "1",
		WALMB:                "2.4",
		BuffersWritten:       BarPanel{Bars: bars},
		WAL:                  BarPanel{Bars: bars},
		WALWrites:            BarPanel{Bars: bars},
	}
}

func renderSample(v SampleView) []string {
	c := core.NewBuffer(SampleCanvasW, SampleCanvasH)
	DrawSample(c, c.Rect(), v)
	return c.Rows()
}

func TestDrawSampleDrawsSectionsAndKPIs(t *testing.T) {
	rows := renderSample(fullSample())

	for _, want := range []string{
		"SERVER ACTIVITY", "WAITS", "DATA I/O", "CHECKPOINTS / WAL",
		"SESSIONS", "TRANSACTIONS/SEC", "CACHE HIT %", "TUPLES/SEC",
		"ACTIVE SESSIONS BY WAIT TYPE", "TOP WAIT EVENTS",
		"THROUGHPUT MB/SEC", "LATENCY EST", "BLOCKS READ/SEC BY DATABASE",
		"BUFFERS WRITTEN/SEC", "WAL RECORDS/SEC", "WAL WRITES / SYNCS",
		"Sessions", "151", "Blocked", "TPS", "1234",
		"Active Sessions", "CPU % of Active", "Read MB/sec", "12.5",
		"Timed Checkpoints", "Requested", "WAL MB/sec", "2.4",
	} {
		if !rowsContain(rows, want) {
			t.Errorf("Sample dashboard is missing %q", want)
		}
	}
}

// Hidden sessions are a KPI only when there are some: a role that sees
// everything has nothing to be told.
func TestDrawSampleHiddenOnlyWhenSome(t *testing.T) {
	if rowsContain(renderSample(fullSample()), "Hidden") {
		t.Error("Hidden drawn with no hidden sessions")
	}
	v := fullSample()
	v.Hidden = "3"
	if !rowsContain(renderSample(v), "Hidden") {
		t.Error("Hidden missing with hidden sessions")
	}
}

func TestDrawSampleLatencyEstimate(t *testing.T) {
	v := fullSample()
	v.IOTimingOff = true
	if !rowsContain(renderSample(v), "LATENCY EST") {
		t.Error("missing estimate label")
	}
}

func TestDrawSampleSectionGeometry(t *testing.T) {
	rows := renderSample(fullSample())

	// Activity is two rows shorter than the other sections and Waits two
	// rows taller, so the four still add up to the canvas.
	wantAt := map[int]string{
		0:  "pg18",
		2:  "SERVER ACTIVITY",
		12: "WAITS",
		26: "DATA I/O",
		38: "CHECKPOINTS / WAL",
	}
	for row, want := range wantAt {
		if !strings.Contains(rows[row], want) {
			t.Errorf("row %d = %q, want it to carry %q", row, rows[row], want)
		}
	}
	if got := 38 + sampleSectionH; got > SampleCanvasH {
		t.Errorf("sections end at row %d, past the %d-row canvas", got, SampleCanvasH)
	}
}

func TestDrawSampleEmptyView(t *testing.T) {
	rows := renderSample(SampleView{})

	if !rowsContain(rows, "CHECKPOINTS / WAL") {
		t.Error("an empty Sample view drew no sections")
	}
	// An absent KPI reads as absent, not as zero.
	if !rowsContain(rows, "—") {
		t.Error("missing KPI values should render as a dash")
	}
}

// DrawHistory reports where it drew, so a click can be turned back into the
// sample under it. Every hit has to sit inside the canvas and carry series;
// a hit whose rect is stale points the reader at the wrong numbers.
func TestDrawHistoryReportsChartHits(t *testing.T) {
	c := core.NewBuffer(HistoryCanvasW, HistoryCanvasH)
	hits := DrawHistory(c, c.Rect(), fullHistory())

	if len(hits) != 12 {
		t.Fatalf("DrawHistory reported %d hits, want one per chart panel (12)", len(hits))
	}
	for _, h := range hits {
		if len(h.Series) == 0 {
			t.Errorf("%s reported a hit with no series", h.Title)
		}
		if h.Plot.X < 0 || h.Plot.Y < 0 || h.Plot.Right() > HistoryCanvasW || h.Plot.Bottom() > HistoryCanvasH {
			t.Errorf("%s plot %+v falls outside the canvas", h.Title, h.Plot)
		}
	}
}

// The rightmost column of a plot is the newest bucket, and a column left of
// the data reports no bucket at all.
func TestDrawHistoryHitBucketMapsColumnsToSamples(t *testing.T) {
	c := core.NewBuffer(HistoryCanvasW, HistoryCanvasH)
	hits := DrawHistory(c, c.Rect(), fullHistory())
	h := hits[0]

	buckets := charts.BucketCount(h.Series)
	if got := h.Bucket(h.Plot.Right() - 1); got != buckets-1 {
		t.Errorf("rightmost column = bucket %d, want the newest (%d)", got, buckets-1)
	}
	if got := h.Bucket(h.Plot.X - 1); got != -1 {
		t.Errorf("a column outside the plot = bucket %d, want -1", got)
	}
	if buckets < h.Plot.W {
		if got := h.Bucket(h.Plot.X); got != -1 {
			t.Errorf("a column predating the data = bucket %d, want -1", got)
		}
	}
}

func TestSampleLatencyReadSurvivesUnavailableWrite(t *testing.T) {
	v := fullSample()
	v.IOLatency.Bars = []charts.Bar{{Label: "read", Short: "Read", Value: 2.5}, {Label: "write", Short: "Write", Value: math.NaN()}}
	rows := renderSample(v)
	if !rowsContain(rows, "2.5") || !rowsContain(rows, "n/a") {
		t.Errorf("expected read estimate and unavailable write: %v", rows)
	}
}

func TestSampleLatencyPrecisionDistinguishesPositiveValuesFromZero(t *testing.T) {
	for _, tc := range []struct {
		value float64
		want  string
	}{
		{0, "0.0"}, {0.001, "0.001"}, {0.005, "0.005"}, {0.01, "0.01"},
		{0.05, "0.05"}, {0.1, "0.10"}, {1, "1.0"}, {10, "10"}, {50, "50"}, {100, "100"},
	} {
		t.Run(fmt.Sprint(tc.value), func(t *testing.T) {
			v := fullSample()
			v.IOLatency.Bars = []charts.Bar{{Label: "read", Value: tc.value}, {Label: "write", Value: math.NaN()}}
			rows := renderSample(v)
			y := panelRow(t, rows, "LATENCY EST")
			// The latency panel is the middle third.
			if !strings.Contains(cols(rows[y+1], 50, 100), tc.want) || !strings.Contains(cols(rows[y+2], 50, 100), "n/a") {
				t.Errorf("latency %v: expected %q and n/a in %q", tc.value, tc.want, rows[y:y+3])
			}
		})
	}
}

func TestHistoryLatencyScaleShowsSmallValues(t *testing.T) {
	v := fullHistory()
	v.IOLatency = testSeries("ms/Read", 0.01, 0.005, 0.01)
	c, h := renderLatency(t, 120, v)
	if axis := c.Text(h.Plot.X-8, h.Plot.Y, 8); !strings.Contains(axis, "0.01") {
		t.Errorf("small latency axis should show a scale near 0.01 ms, got %q", axis)
	}
}

// The same stored data must select the same scale when the terminal widens.
// A retained outlier must fit the axis rather than be silently clipped.
func TestHistoryLatencyScaleOutlierResizeAndGaps(t *testing.T) {
	for _, width := range []int{120, 180} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			v := fullHistory()
			v.IOLatency = testSeries("ms/Read", 0.01, math.NaN(), 100)
			c, h := renderLatency(t, width, v)
			if !math.IsNaN(h.Series[0].Values[1]) {
				t.Fatal("unavailable value was changed")
			}
			axis := c.Text(h.Plot.X-8, h.Plot.Y, 8)
			if !strings.Contains(axis, "100") {
				t.Errorf("axis should include the outlier at width %d: %q", width, axis)
			}
			x := charts.ColumnAt(h.Plot, 1, 3)
			for y := h.Plot.Y; y < h.Plot.Bottom(); y++ {
				glyph := c.Text(x, y, 1)
				if strings.ContainsAny(glyph, "▁▂▃▄▅▆▇█") {
					t.Errorf("gap drew a bar at %d,%d: %q", x, y, glyph)
				}
			}
		})
	}
}

func TestHistoryLatencyAxisAcrossMagnitudes(t *testing.T) {
	for _, tc := range []struct {
		value float64
		top   string
	}{
		{0, "1.0"}, {0.001, "0.001"}, {0.005, "0.005"}, {0.01, "0.01"},
		{0.05, "0.05"}, {0.1, "0.10"}, {1, "1.0"}, {10, "10"}, {50, "50"}, {100, "100"},
	} {
		t.Run(fmt.Sprint(tc.value), func(t *testing.T) {
			v := fullHistory()
			v.IOLatency = testSeries("ms/Read", tc.value, math.NaN(), tc.value)
			c, h := renderLatency(t, 150, v)
			axis := c.Text(h.Plot.X-8, h.Plot.Y, 8)
			if !strings.Contains(axis, tc.top) {
				t.Errorf("axis for %v ms = %q; want %q", tc.value, axis, tc.top)
			}
		})
	}
}

// renderLatency draws History at width and returns the latency panel's hit.
func renderLatency(t *testing.T, width int, v HistoryView) (*core.Buffer, charts.PlotHit) {
	t.Helper()
	c := core.NewBuffer(width, HistoryCanvasH)
	for _, h := range DrawHistory(c, c.Rect(), v) {
		if strings.HasPrefix(h.Title, "LATENCY EST") {
			return c, h
		}
	}
	t.Fatalf("no latency plot at width %d", width)
	return nil, charts.PlotHit{}
}

// panelRow is the row carrying a panel's title.
func panelRow(t *testing.T, rows []string, title string) int {
	t.Helper()
	for y, r := range rows {
		if strings.Contains(r, title) {
			return y
		}
	}
	t.Fatalf("no panel titled %q", title)
	return 0
}

// cols is the runes of row in [from, to); every cell here is one wide.
func cols(row string, from, to int) string {
	r := []rune(row)
	return string(r[min(from, len(r)):min(to, len(r))])
}

// A section too narrow for its row keeps its first panel at full width, plots
// and hits agreeing, and gets the others back when it grows.
func TestDrawHistoryNarrowKeepsOnePanelPerSection(t *testing.T) {
	v := fullHistory()
	for _, tc := range []struct{ width, hits int }{{40, 4}, {80, 8}, {150, 12}, {40, 4}} {
		c := core.NewBuffer(tc.width, HistoryCanvasH)
		hits := DrawHistory(c, c.Rect(), v)
		if len(hits) != tc.hits {
			t.Fatalf("width %d: %d plots, want %d", tc.width, len(hits), tc.hits)
		}
		if hits[0].Title != "SESSIONS" || &hits[0].Series[0] != &v.Sessions[0] {
			t.Errorf("width %d: first plot = %q, want the sessions", tc.width, hits[0].Title)
		}
		for _, h := range hits {
			if h.Plot.Right() > tc.width || h.TimeRow.Y != h.Plot.Bottom() {
				t.Errorf("width %d: %s plot %+v, time row %+v", tc.width, h.Title, h.Plot, h.TimeRow)
			}
		}
	}
}

// An emptied source loses its hit, not its heading; a replaced one is back.
func TestDrawHistoryReplacedWaitsRetiresOldHitWithoutHidingHeading(t *testing.T) {
	v := fullHistory()
	waits := func() *charts.PlotHit {
		c := core.NewBuffer(40, HistoryCanvasH)
		hits := DrawHistory(c, c.Rect(), v)
		if !strings.Contains(c.Row(16), "WAITS") {
			t.Fatal("the waits heading is missing")
		}
		for i := range hits {
			if hits[i].Title == "ACTIVE SESSIONS BY WAIT TYPE" {
				return &hits[i]
			}
		}
		return nil
	}
	if waits() == nil {
		t.Fatal("no waits plot to start with")
	}
	v.Waits = nil
	if h := waits(); h != nil {
		t.Fatalf("an empty source kept a hit: %+v", h)
	}
	v.Waits = testSeries("New wait", 8, 9)
	if h := waits(); h == nil || &h.Series[0] != &v.Waits[0] {
		t.Fatal("the replaced source's plot did not come back")
	}
}

func TestDrawSampleTinyHeaderDoesNotPaintOutsideCanvas(t *testing.T) {
	c := core.NewBuffer(35, 10)
	c.Fill('!', tcell.StyleDefault)
	v := fullSample()
	v.Header.Host = "host must be clipped"
	r := core.Rect{X: 3, Y: 2, W: 25, H: 1}
	DrawSample(c, r, v)
	if !strings.Contains(c.Row(2), "pg18") {
		t.Fatal("one-row Sample lost its header")
	}
	for y := range 10 {
		for x := range 35 {
			if cell, _, _ := c.Get(x, y); !r.Contains(x, y) && cell != "!" {
				t.Fatalf("Sample painted outside its rect at %d,%d", x, y)
			}
		}
	}
}

// A database's name shows in full on a panel up to half its width.
func TestLabelledBarsShowLongNames(t *testing.T) {
	name := "pgms_test_am123456"
	v := fullSample()
	v.DatabaseReads = BarPanel{Bars: []charts.Bar{{Label: name, Value: 5}}}
	if !rowsContain(renderSample(v), name+" ") {
		t.Errorf("the name is cut:\n%s", strings.Join(renderSample(v), "\n"))
	}
}
