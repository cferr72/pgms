package tui

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/propsheet"
)

func TestIndexRecommendation(t *testing.T) {
	for _, tc := range []struct {
		name            string
		s               pgmo.BTreeIndexStats
		rec, reasonPart string
	}{
		{"empty index", pgmo.BTreeIndexStats{AvgLeafDensity: math.NaN(), LeafFragmentation: math.NaN()}, "None", "no leaf pages"},
		{"sparse leaves", pgmo.BTreeIndexStats{LeafPages: 547, AvgLeafDensity: 30.2}, "Reindex", "density < 50%"},
		{"out of order", pgmo.BTreeIndexStats{LeafPages: 100, AvgLeafDensity: 88, LeafFragmentation: 45}, "Reindex", "fragmentation > 30%"},
		{"at the thresholds", pgmo.BTreeIndexStats{LeafPages: 100, AvgLeafDensity: 50, LeafFragmentation: 30}, "None", "dense and in order"},
		{"freshly built", pgmo.BTreeIndexStats{LeafPages: 100, AvgLeafDensity: 90}, "None", "dense and in order"},
	} {
		rec, reason := indexRecommendation(&tc.s)
		if rec != tc.rec || !strings.Contains(reason, tc.reasonPart) {
			t.Errorf("%s: %q, %q; want %q, …%q…", tc.name, rec, reason, tc.rec, tc.reasonPart)
		}
	}
}

func TestPctText(t *testing.T) {
	if got := pctText(math.NaN()); got != "—" {
		t.Errorf("NaN = %q, want —", got)
	}
	if got := pctText(30.149); got != "30.1 %" {
		t.Errorf("30.149 = %q, want 30.1 %%", got)
	}
}

// TestIndexStatsRowsUnmeasured: an index pgstatindex cannot measure is a
// note, not a failed page, and is not sent to the server (r has no
// connection; a read would panic).
func TestIndexStatsRowsUnmeasured(t *testing.T) {
	for _, tc := range []struct {
		name        string
		i           pgmo.Index
		partitioned bool
		want        string
	}{
		{"hash", pgmo.Index{Name: "h", Method: "hash"}, false, "B-tree indexes only; this one is hash"},
		{"partitioned", pgmo.Index{Name: "p", Method: "btree"}, true, "partitioned index holds no data"},
	} {
		rows, err := indexStatsRows(context.Background(), indexRelation{}, &tc.i, tc.partitioned)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(rows) != 1 {
			t.Fatalf("%s: %d rows, want one note", tc.name, len(rows))
		}
		n, ok := rows[0].(*propsheet.NoteRow)
		if !ok || !strings.Contains(n.Text(), tc.want) {
			t.Errorf("%s: row %#v, want a note with %q", tc.name, rows[0], tc.want)
		}
	}
}
