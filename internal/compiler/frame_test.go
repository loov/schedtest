package compiler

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

// Both caller values survive the second call and the following pause.
// Only the helper's argument and the final result need an active slot.
func TestSharedCallerSlots(t *testing.T) {
	value := func(n int64) ssa.Value { return ssa.NewConst(constant.MakeInt64(n), types.Typ[types.Int]) }
	input, first, param, second := value(1), value(2), value(3), value(4)
	left := &continuation{live: map[ssa.Value]bool{input: true}}
	right := &continuation{live: map[ssa.Value]bool{input: true, first: true}}
	b := body{
		shared: map[*ssa.BasicBlock]*ssa.BasicBlock{},
		calls:  []*continuation{left, right},
		vals:   []ssa.Value{input, first, param, second},
		layout: new(layout),
		gates: []gate{
			{caller: left, live: []ssa.Value{param}},
			{live: []ssa.Value{input, first, second}},
		},
	}
	b.assignSlots(&emitter{})
	if len(b.saved) != 1 || b.gates[0].slots[0] != b.gates[1].slots[2] {
		t.Fatalf("want one active register, got %v", b.saved)
	}
	if !slices.Equal(left.saved, []ssa.Value{input}) || !slices.Equal(right.saved, []ssa.Value{input, first}) {
		t.Fatalf("caller registers %v and %v", left.saved, right.saved)
	}
}

// A value can be local to one invocation and live in its caller
// during the next one. Its reserved field is available in both.
func TestNestedCallerSlots(t *testing.T) {
	v := ssa.NewConst(constant.MakeInt64(1), types.Typ[types.Int])
	outer := new(continuation)
	inner := &continuation{parent: outer, live: map[ssa.Value]bool{v: true}}
	b := body{
		calls:  []*continuation{inner, outer},
		vals:   []ssa.Value{v},
		layout: new(layout),
		gates: []gate{
			{caller: inner, live: []ssa.Value{v}},
			{caller: outer, live: []ssa.Value{v}},
			{live: []ssa.Value{v}},
		},
	}
	b.assignSlots(&emitter{})
	if len(b.saved) != 0 || !b.callerSlots[v] {
		t.Fatal("duplicate active storage for a saved register")
	}
}

func TestGuardOnly(t *testing.T) {
	cmp := new(ssa.BinOp)
	branch := &ssa.If{Cond: cmp}
	uses := cmp.Referrers()
	*uses = []ssa.Instruction{&ssa.DebugRef{X: cmp}, branch}
	if !guardOnly(cmp, branch) {
		t.Fatal("debug reference kept a dead comparison")
	}
	*uses = append(*uses, &ssa.Return{Results: []ssa.Value{cmp}})
	if guardOnly(cmp, branch) {
		t.Fatal("discarded a returned comparison")
	}
}

func TestReturnPCType(t *testing.T) {
	first := &continuation{landing: &ssa.BasicBlock{Index: 1}}
	for _, tc := range []struct {
		index int
		want  string
	}{{255, "uint8"}, {256, "uint16"}, {65535, "uint16"}, {65536, "int"}} {
		last := &continuation{landing: &ssa.BasicBlock{Index: tc.index}}
		for _, calls := range [][]*continuation{{last, first}, {first, last}} {
			if got := returnPCType(calls); got != tc.want {
				t.Fatalf("landing %d needs %s, got %s", tc.index, tc.want, got)
			}
		}
	}
}
