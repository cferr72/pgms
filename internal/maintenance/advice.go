package maintenance

import (
	"fmt"
	"math"

	"github.com/radix29/pgmo"
)

// ReindexAdvice's thresholds: a B-tree's leaf pages are built fillfactor
// full (90 by default), so a density below half is mostly dead space a
// REINDEX gives back; fragmentation is the share of leaf pages out of
// physical order, which turns a range scan's reads into seeks.
const (
	reindexLeafDensityPct   = 50
	reindexFragmentationPct = 30
)

// ReindexAdvice reports whether a REINDEX is worth its while for an index
// measured as s, by the thresholds above, and why: Index Properties'
// recommendation and maint index-fragmentation's suggestion.
func ReindexAdvice(s *pgmo.BTreeIndexStats) (reindex bool, reason string) {
	switch {
	case s.LeafPages == 0 || math.IsNaN(s.AvgLeafDensity):
		return false, "The index has no leaf pages"
	case s.LeafPages == 1 && s.InternalPages == 0 && s.EmptyPages == 0 && s.DeletedPages == 0:
		// However few rows it holds, a rebuilt index has a leaf page too.
		return false, "The index is a single leaf page"
	case s.AvgLeafDensity < reindexLeafDensityPct:
		return true, fmt.Sprintf("Leaf density < %d%%", reindexLeafDensityPct)
	case s.LeafFragmentation > reindexFragmentationPct:
		return true, fmt.Sprintf("Leaf fragmentation > %d%%", reindexFragmentationPct)
	}
	return false, "Leaf pages are dense and in order"
}
