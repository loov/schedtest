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
