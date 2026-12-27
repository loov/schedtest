package ssac

import (
	"go/constant"
	"go/types"
	"slices"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestSavedSlots(t *testing.T) {
	a := ssa.NewConst(constant.MakeInt64(1), types.Typ[types.Int])
	b := ssa.NewConst(constant.MakeInt64(2), types.Typ[types.Int])
	c := ssa.NewConst(constant.MakeInt64(3), types.Typ[types.Int])
	u := ssa.NewConst(constant.MakeInt64(4), types.Typ[types.Uint])
	p := ssa.NewConst(nil, types.NewPointer(a.Type()))
	q := ssa.NewConst(nil, p.Type())
	frame := body{gates: []gate{
		{live: []ssa.Value{b, p}},
		{live: []ssa.Value{a, u, b, q}},
		{live: []ssa.Value{c, p, a}},
	}}
	frame.assignSlots(&emitter{})
	if len(frame.saved) != 5 {
		t.Fatalf("got %d fields, want two ints, one uint and two pointers", len(frame.saved))
	}
	for i, g := range frame.gates {
		seen := map[ssa.Value]bool{}
		for j, v := range g.live {
			slot := g.slots[j]
			if !slices.Contains(frame.saved, slot) || seen[slot] || !types.Identical(slot.Type(), v.Type()) || !scalar(v.Type()) && slot != v {
				t.Fatalf("gate %d: invalid slot %v for %v", i, slot, v)
			}
			seen[slot] = true
		}
	}
}
