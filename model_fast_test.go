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
// additions, so the 64 instruction block limit falls at each position of a
// field read.
func sumWide0(w *wide, x int64) int64 {
	return w.F00 + w.F01 + w.F02 + w.F03 + w.F04 + w.F05 + w.F06 + w.F07 + w.F08 + w.F09 + w.F10 + w.F11 + w.F12 + w.F13 + w.F14 + w.F15 + w.F16 + w.F17 + w.F18 + w.F19 + w.F20 + w.F21 + w.F22 + w.F23 + w.F24 + w.F25 + w.F26 + w.F27 + w.F28 + w.F29 + w.F30 + w.F31 + w.F32 + w.F33 + w.F34 + w.F35 + w.F36 + w.F37 + w.F38 + w.F39
}

func sumWide1(w *wide, x int64) int64 {
	return x + w.F00 + w.F01 + w.F02 + w.F03 + w.F04 + w.F05 + w.F06 + w.F07 + w.F08 + w.F09 + w.F10 + w.F11 + w.F12 + w.F13 + w.F14 + w.F15 + w.F16 + w.F17 + w.F18 + w.F19 + w.F20 + w.F21 + w.F22 + w.F23 + w.F24 + w.F25 + w.F26 + w.F27 + w.F28 + w.F29 + w.F30 + w.F31 + w.F32 + w.F33 + w.F34 + w.F35 + w.F36 + w.F37 + w.F38 + w.F39
}

func sumWide2(w *wide, x int64) int64 {
	return x + x + w.F00 + w.F01 + w.F02 + w.F03 + w.F04 + w.F05 + w.F06 + w.F07 + w.F08 + w.F09 + w.F10 + w.F11 + w.F12 + w.F13 + w.F14 + w.F15 + w.F16 + w.F17 + w.F18 + w.F19 + w.F20 + w.F21 + w.F22 + w.F23 + w.F24 + w.F25 + w.F26 + w.F27 + w.F28 + w.F29 + w.F30 + w.F31 + w.F32 + w.F33 + w.F34 + w.F35 + w.F36 + w.F37 + w.F38 + w.F39
}

// interpretBlock runs ops the way GenerateBlocks code would.
func interpretBlock(ops []instruction) func(*Executor, *int, []int64, []int64) {
	return func(e *Executor, pc *int, r, k []int64) {
		get := func(i int32) int64 {
			if i < 0 {
				return k[^i]
			}
			return r[i]
		}
		for _, op := range ops {
			switch op.kind {
			case address, fieldLoad:
				if get(op.x) == 0 {
					e.NilDereference()
				}
				r[op.dst] = get(op.x) + int64(op.y)
			case loadWord:
				r[op.dst] = e.Load(get(op.x))
			case storeWord:
				e.Store(get(op.x), get(op.y))
			case equal:
				r[op.dst] = boolWord(get(op.x) == get(op.y))
			case unequal:
				r[op.dst] = boolWord(get(op.x) != get(op.y))
			case integerOp:
				r[op.dst] = e.Integer(token.Token(op.aux), get(op.x), get(op.y))
			case sliceAddress:
				r[op.dst] = e.Index(get(op.x), get(op.y), int64(op.aux))
			case sliceLength:
				r[op.dst] = e.Len(get(op.x))
			case negate:
				r[op.dst] = boolWord(get(op.x) == 0)
			default:
				panic("unexpected register opcode")
			}
			*pc++
		}
	}
}

// TestBlockAfterFieldLoad checks a field address whose load starts a
// compiled block. Fusing the pair would skip the block and write the
// block's register zero.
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
		// Callees compile when first called.
		if _, err := m.Explore(Options{}); err != nil {
			t.Fatal(err)
		}
		if compiledOnly {
			if m.model.compiledBlocks == nil {
				t.Fatal("missing compiled graph")
			}
			for _, f := range m.model.funcs {
				if len(f.bodies) != len(f.code) {
					t.Fatal("unbound instructions", f.fn)
				}
			}
			continue
		}
		var keys []string
		for _, f := range m.model.funcs {
			f.blocks(func(pc int, key string, ops []instruction) {
				// Bind only blocks that follow an unbound field address.
				if pc == 0 || f.fast[pc-1].kind != fieldLoad {
					return
				}
				if _, loaded := compiled.LoadOrStore(key, registerBlock(interpretBlock(ops))); !loaded {
					keys = append(keys, key)
				}
			})
		}
		defer haveBlocks.Store(haveBlocks.Load())
		haveBlocks.Store(true)
		m, err = Compile(scenario)
		for _, key := range keys {
			compiled.Delete(key)
		}
		if err != nil {
			t.Fatal(err)
		}
		if m.CompiledBlocks == 0 {
			t.Fatal("no blocks bound")
		}
		if _, err := m.Explore(Options{}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestInstructionBudget puts a nil pointer access just inside and just
// outside the available instruction budget. The first field read takes
// two instructions even when the interpreter fuses them.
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
	modes := []string{"fast", "reference", "region", "block"}
	if compiledOnly {
		modes = []string{"compiled"}
	}
	for _, mode := range modes {
		for left := 0; left <= 4; left++ {
			s := m.model.view(m.Initial).fork(0)
			v := Executor{image: s, t: &s.actors[0]}
			f := v.t.top()
			if compiledOnly {
				v.compiledPrefix = instructionLimit - left
				v.runCompiled()
			} else {
				fn := *f.function
				f.function = &fn
				if f.fast[1].kind != fieldLoad || f.fast[3].kind != fieldLoad {
					t.Fatalf("expected two field loads, got %v", f.fast)
				}
				block := interpretBlock(f.fast[:6])
				f.fast = slices.Clone(f.fast)
				switch mode {
				case "region":
					f.region = func(e *Executor, pc *int, r, k []int64, budget int) int {
						block(e, pc, r, k)
						return 6
					}
					f.fast[0] = instruction{kind: nativeRegion}
				case "block":
					f.native = []registerBlock{block}
					f.fast[0] = instruction{kind: nativeBlock, x: 6}
				}
				v.reference = mode == "reference"
				v.runFrames(instructionLimit - left)
				v.reference = false
			}
			if left < 4 {
				if !v.limited || f.pc != left {
					t.Errorf("%s left %d: pc %d, want instruction limit: %s", mode, left, f.pc, v.failure)
				}
			} else if v.limited || !strings.Contains(v.failure, string(nilDereference)) {
				t.Errorf("%s left %d: want nil panic, got %q", mode, left, v.failure)
			}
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
	s := m.model.view(m.Initial).fork(0)
	v := Executor{image: s, t: &s.actors[0]}
	f := v.t.top()
	var branch int
	if compiledOnly {
		branch = slices.IndexFunc(f.code, func(ins ssa.Instruction) bool { _, ok := ins.(*ssa.If); return ok })
		if branch < 0 {
			t.Fatal("missing branch")
		}
		v.compiledPrefix = instructionLimit - branch
		v.runCompiled()
	} else {
		branch = slices.IndexFunc(f.fast, func(op instruction) bool { return op.branch })
		if branch < 0 {
			t.Fatal("missing fused branch")
		}
		// The fused operation starts one instruction before the branch.
		branch++
		v.runFrames(instructionLimit - branch)
	}
	if !v.limited || f.pc != branch {
		t.Errorf("branch at %d crossed the limit, pc %d: %s", branch, f.pc, v.failure)
	}
}

func TestCompiledPanicCount(t *testing.T) {
	var v Executor
	for _, tt := range []struct{ first, current int }{{12, 15}, {1, 4}} {
		v.compiledPrefix = 0
		func() {
			defer func() {
				if p := recover(); p != nilDereference {
					t.Errorf("panic = %v", p)
				}
			}()
			defer v.CountOnPanic(&tt.current, tt.first)
			v.NilDereference()
		}()
		if v.compiledPrefix != 3 {
			t.Errorf("completed %d instructions before panic, want 3", v.compiledPrefix)
		}
	}
}

func TestNarrowRegion(t *testing.T) {
	f := &function{fast: []instruction{{kind: narrowInteger, aux: uint16(token.ADD) | uint16(types.Uint8)<<8}, {kind: jump}, {kind: integerOp}, {kind: ret}, {kind: jump}}}
	k, ok := f.regionKey()
	if !ok {
		t.Fatal("narrow operation not covered")
	}
	f.fast[0].aux = uint16(token.ADD) | uint16(types.Int8)<<8
	if other, ok := f.regionKey(); !ok || k == other {
		t.Fatal("signedness missing from key")
	}
	f.fast[0].aux = uint16(token.REM) | uint16(types.Uint8)<<8
	if inRegion(f.fast[0]) {
		t.Fatal("unexpected signedness-dependent operation")
	}
}

// Both functions refer to array zero. The length and stride live in a
// per-function table, so the register operands alone do not identify
// interchangeable machine code.
func TestArrayRegion(t *testing.T) {
	f := &function{fast: []instruction{{kind: arrayAddress}, {kind: jump}, {kind: loadWord}, {kind: jump}}, arrays: []arrayShape{{n: 3, size: 1}}}
	key, ok := f.regionKey()
	if !ok {
		t.Fatal("missing array code")
	}
	for _, shape := range []arrayShape{{n: 2, size: 1}, {n: 3, size: 2}, {n: 3, size: 1<<33 + 1}, {n: 1<<33 + 3, size: 1}} {
		f.arrays[0] = shape
		if k, ok := f.regionKey(); !ok || k == key {
			t.Fatal("array key collision", shape)
		}
	}
	defer haveBlocks.Store(haveBlocks.Load())
	old := "R3" + key[2:]
	RegisterRegion(old, func(*Executor, *int, []int64, []int64, int) int { panic("stale registration") })
	defer compiledRegions.Delete(old)
	f.arrays[0] = arrayShape{n: 3, size: 1}
	new(program).bindBlocks(f)
	if f.region != nil {
		t.Fatal("bound stale code")
	}
}

// TestSliceStride checks the allocation-free size test against Go's
// layout. The model still reserves a word for an empty value.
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
					if &xs[0] != nil {
						panic("slice")
					}
				case 3:
					if &p[0] != nil {
						panic("array")
					}
				}
			})
		}, Options{})
	}
}
