package tui

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/propsheet"
)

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
