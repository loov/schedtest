package schedtest

import (
	"go/types"
	"testing"

	"github.com/loov/schedtest/internal/lane"
)

func TestLaneCapturedNil(t *testing.T) {
	c := laneScan{Facts: lane.NewFacts()}
	for _, typ := range []types.Type{types.NewSlice(types.Typ[types.Int]), types.NewMap(types.Typ[types.Int], types.Typ[types.Int])} {
		captured := c.known([]int64{0, 0}, typ)
		known := c.Intern(lane.Fact{Values: []int64{1, 1}})
		joined, ok := c.Join(known, captured)
		_, slice := typ.(*types.Slice)
		if !ok || !captured.Null || (joined.Values == nil) != slice {
			t.Errorf("%s: joined a captured nil with a populated value and got %+v", typ, joined)
		}
	}
}

// A zero-sized element has an address, but no words to move with its lane.
func TestLaneEmptyColumn(t *testing.T) {
	for _, infer := range []bool{false, true} {
		m, err := CompileCaseWithConfig(ModelConfig{MaxInstructions: 10000}, infer, func(s *Scenario, infer bool) {
			rows := make([]struct{}, 3)
			for i := range rows {
				s.Go("worker", func(*Actor) { rows[i] = struct{}{} })
			}
			if infer {
				InferLanes(s, 0, len(rows))
			} else {
				Lanes(s, 0, rows)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if size := managed(m).indexed.columns[0].size; size != 0 {
			t.Errorf("infer=%v: got a column of %d words for an empty struct", infer, size)
		}
	}
}
