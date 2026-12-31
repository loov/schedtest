package schedtest

import (
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// wide has enough fields for one straight-line read to span several
// compiled blocks. Use int64 to keep each add in a block on 386.
type wide struct {
	F00, F01, F02, F03, F04, F05, F06, F07, F08, F09 int64
	F10, F11, F12, F13, F14, F15, F16, F17, F18, F19 int64
	F20, F21, F22, F23, F24, F25, F26, F27, F28, F29 int64
	F30, F31, F32, F33, F34, F35, F36, F37, F38, F39 int64
}

// sumWide0, sumWide1 and sumWide2 read every field after zero, one or two
// additions. This shifts the field reads across compiled block boundaries.
func sumWide0(w *wide, x int64) int64 {
	return w.F00 + w.F01 + w.F02 + w.F03 + w.F04 + w.F05 + w.F06 + w.F07 + w.F08 + w.F09 + w.F10 + w.F11 + w.F12 + w.F13 + w.F14 + w.F15 + w.F16 + w.F17 + w.F18 + w.F19 + w.F20 + w.F21 + w.F22 + w.F23 + w.F24 + w.F25 + w.F26 + w.F27 + w.F28 + w.F29 + w.F30 + w.F31 + w.F32 + w.F33 + w.F34 + w.F35 + w.F36 + w.F37 + w.F38 + w.F39
}

func sumWide1(w *wide, x int64) int64 {
	return x + w.F00 + w.F01 + w.F02 + w.F03 + w.F04 + w.F05 + w.F06 + w.F07 + w.F08 + w.F09 + w.F10 + w.F11 + w.F12 + w.F13 + w.F14 + w.F15 + w.F16 + w.F17 + w.F18 + w.F19 + w.F20 + w.F21 + w.F22 + w.F23 + w.F24 + w.F25 + w.F26 + w.F27 + w.F28 + w.F29 + w.F30 + w.F31 + w.F32 + w.F33 + w.F34 + w.F35 + w.F36 + w.F37 + w.F38 + w.F39
}

func sumWide2(w *wide, x int64) int64 {
	return x + x + w.F00 + w.F01 + w.F02 + w.F03 + w.F04 + w.F05 + w.F06 + w.F07 + w.F08 + w.F09 + w.F10 + w.F11 + w.F12 + w.F13 + w.F14 + w.F15 + w.F16 + w.F17 + w.F18 + w.F19 + w.F20 + w.F21 + w.F22 + w.F23 + w.F24 + w.F25 + w.F26 + w.F27 + w.F28 + w.F29 + w.F30 + w.F31 + w.F32 + w.F33 + w.F34 + w.F35 + w.F36 + w.F37 + w.F38 + w.F39
}

// Check that calls after long sequences of field loads bind all instructions.
func TestBlockAfterFieldLoad(t *testing.T) {
	for _, scenario := range []func(*Scenario){
		func(s *Scenario) {
			w := &wide{F00: 1, F39: 2}
			s.Go("", func(a *Actor) {
				if sumWide0(w, 1) != 3 || sumWide1(w, 1) != 4 || sumWide2(w, 1) != 5 {
					a.Fatal("sum")
				}
			})
		},
	} {
		m, err := Compile(scenario)
		if err != nil {
			t.Fatal(err)
		}
		if managed(m).compiledBlocks == nil {
			t.Fatal("missing compiled graph")
		}
		// The package compiler binds the callees before the first step.
		long := false
		for _, f := range managed(m).funcs {
			long = long || len(f.code) > frameSpan
			if len(f.bodies) != len(f.code) {
				t.Fatal("unbound instructions", f.fn)
			}
		}
		if !long {
			t.Fatal("no function spans two blocks")
		}
		if _, err := m.Explore(Options{}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestInstructionBudget puts a nil pointer access just inside and just
// outside the available instruction budget. The first field read takes
// two instructions even when compiled together.
func TestInstructionBudget(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		good := new(wide)
		s.Go("", func(a *Actor) {
			var bad *wide
			if good.F00+bad.F01 != 0 {
				a.Step("never")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	for left := 0; left <= 4; left++ {
		s := managed(m).view(m.Initial).fork(0)
		v := executor{image: s, t: &s.actors[0]}
		f := v.t.top()
		v.compiledPrefix = instructionLimit - left
		v.runCompiled()
		if left < 4 {
			if !v.limited || f.pc != left {
				t.Errorf("left %d: pc %d, want instruction limit: %s", left, f.pc, v.failure)
			}
		} else if v.limited || !strings.Contains(v.failure, string(nilDereference)) {
			t.Errorf("left %d: want nil panic, got %q", left, v.failure)
		}
	}
}

func TestBranchBudget(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		x := 1
		s.Go("", func(a *Actor) {
			if x == 0 {
				a.Step("never")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	s := managed(m).view(m.Initial).fork(0)
	v := executor{image: s, t: &s.actors[0]}
	f := v.t.top()
	branch := slices.IndexFunc(f.code, func(ins ssa.Instruction) bool { _, ok := ins.(*ssa.If); return ok })
	if branch < 0 {
		t.Fatal("missing branch")
	}
	v.compiledPrefix = instructionLimit - branch
	v.runCompiled()
	if !v.limited || f.pc != branch {
		t.Errorf("branch at %d crossed the limit, pc %d: %s", branch, f.pc, v.failure)
	}
}

func TestSliceStride(t *testing.T) {
	field := func(name string, typ types.Type) *types.Var {
		return types.NewField(token.NoPos, nil, name, typ, false)
	}
	integer := types.Typ[types.Int]
	empty := types.NewStruct([]*types.Var{field("Z", types.NewArray(integer, 0))}, nil)
	slot := types.NewStruct([]*types.Var{
		field("data", types.NewSlice(integer)),
		field("last", types.NewPointer(integer)),
		field("tail", empty),
	}, nil)
	for _, elem := range []types.Type{
		integer, empty, slot, types.NewPointer(empty),
		types.NewArray(empty, 3), types.NewArray(slot, 0), types.NewArray(slot, 2),
		types.NewStruct([]*types.Var{field("Z", empty), field("_", integer)}, nil),
	} {
		want := width(elem)
		if gcSizes.Sizeof(elem) == 0 {
			want = 0
		}
		for _, length := range []int64{-1, 0, 3} {
			var typ types.Type = types.NewSlice(elem)
			if length >= 0 {
				typ = types.NewPointer(types.NewArray(elem, length))
			}
			n, stride, ok := indexLayout(typ)
			if !ok || n != length || stride != want {
				t.Errorf("%v: layout (%d, %d, %t), want (%d, %d, true)", typ, n, stride, ok, length, want)
			}
		}
		allocs := testing.AllocsPerRun(100, func() {
			if got := sliceStride(elem); got != want {
				t.Fatalf("%v: stride %d, want %d", elem, got, want)
			}
		})
		if allocs != 0 {
			t.Errorf("%v: %g allocations per stride", elem, allocs)
		}
	}
}

// A function can index an element that exceeds the model limit without
// ever reaching that instruction. Computing its stride is speculative.
func TestUnusedIndexStride(t *testing.T) {
	type huge = [1 << 21]byte
	for _, mode := range []ModelMode{ModelOptimized, ModelReference, ModelCompare} {
		ModelConfig{Mode: mode}.Check(t, func(s *Scenario) {
			s.Go("index", func(a *Actor) {
				var xs []huge
				var p *[1]huge
				switch a.Choose("path", 2) {
				case 2:
					//lint:ignore SA4022 Keep the unreachable index operation in SSA.
					if &xs[0] != nil {
						panic("slice")
					}
				case 3:
					//lint:ignore SA4022 Keep the unreachable index operation in SSA.
					if &p[0] != nil {
						panic("array")
					}
				}
			})
		}, Options{})
	}
}
