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
	} {
		reindex, reason := ReindexAdvice(&tc.s)
		if reindex != tc.reindex || !strings.Contains(reason, tc.reasonPart) {
			t.Errorf("%s: %t, %q; want %t, …%q…", tc.name, reindex, reason, tc.reindex, tc.reasonPart)
		}
	}
}
