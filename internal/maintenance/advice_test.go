package maintenance

import (
	"math"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
)

func TestReindexAdvice(t *testing.T) {
	for _, tc := range []struct {
		name       string
		s          pgmo.BTreeIndexStats
		reindex    bool
		reasonPart string
	}{
		{"empty index", pgmo.BTreeIndexStats{AvgLeafDensity: math.NaN(), LeafFragmentation: math.NaN()}, false, "no leaf pages"},
		{"sparse leaves", pgmo.BTreeIndexStats{LeafPages: 547, AvgLeafDensity: 30.2}, true, "density < 50%"},
		{"out of order", pgmo.BTreeIndexStats{LeafPages: 100, AvgLeafDensity: 88, LeafFragmentation: 45}, true, "fragmentation > 30%"},
		{"at the thresholds", pgmo.BTreeIndexStats{LeafPages: 100, AvgLeafDensity: 50, LeafFragmentation: 30}, false, "dense and in order"},
		{"freshly built", pgmo.BTreeIndexStats{LeafPages: 100, AvgLeafDensity: 90}, false, "dense and in order"},
		{"one sparse leaf alone", pgmo.BTreeIndexStats{LeafPages: 1, AvgLeafDensity: 0.49}, false, "single leaf page"},
		{"one dense leaf alone", pgmo.BTreeIndexStats{LeafPages: 1, AvgLeafDensity: 88}, false, "single leaf page"},
		{"one sparse leaf beside deleted pages", pgmo.BTreeIndexStats{LeafPages: 1, AvgLeafDensity: 0.49, DeletedPages: 546}, true, "density < 50%"},
		{"one sparse leaf beside an empty page", pgmo.BTreeIndexStats{LeafPages: 1, AvgLeafDensity: 0.49, EmptyPages: 1}, true, "density < 50%"},
		{"one sparse leaf below internal pages", pgmo.BTreeIndexStats{TreeLevel: 2, LeafPages: 1, InternalPages: 2, AvgLeafDensity: 0.49}, true, "density < 50%"},
	} {
		reindex, reason := ReindexAdvice(&tc.s)
		if reindex != tc.reindex || !strings.Contains(reason, tc.reasonPart) {
			t.Errorf("%s: %t, %q; want %t, …%q…", tc.name, reindex, reason, tc.reindex, tc.reasonPart)
		}
	}
}
