package schedtest

import (
	"go/token"
	"testing"
)

// wide has enough fields for one straight-line read to span several
// compiled blocks.
type wide struct {
	F00, F01, F02, F03, F04, F05, F06, F07, F08, F09 int
	F10, F11, F12, F13, F14, F15, F16, F17, F18, F19 int
	F20, F21, F22, F23, F24, F25, F26, F27, F28, F29 int
	F30, F31, F32, F33, F34, F35, F36, F37, F38, F39 int
}

// sumWide0, sumWide1 and sumWide2 read every field after zero, one or two
// additions, so the 64 instruction block limit falls at each position of a
// field read.
func sumWide0(w *wide, x int) int {
	return w.F00 + w.F01 + w.F02 + w.F03 + w.F04 + w.F05 + w.F06 + w.F07 + w.F08 + w.F09 + w.F10 + w.F11 + w.F12 + w.F13 + w.F14 + w.F15 + w.F16 + w.F17 + w.F18 + w.F19 + w.F20 + w.F21 + w.F22 + w.F23 + w.F24 + w.F25 + w.F26 + w.F27 + w.F28 + w.F29 + w.F30 + w.F31 + w.F32 + w.F33 + w.F34 + w.F35 + w.F36 + w.F37 + w.F38 + w.F39
}

func sumWide1(w *wide, x int) int {
	return x + w.F00 + w.F01 + w.F02 + w.F03 + w.F04 + w.F05 + w.F06 + w.F07 + w.F08 + w.F09 + w.F10 + w.F11 + w.F12 + w.F13 + w.F14 + w.F15 + w.F16 + w.F17 + w.F18 + w.F19 + w.F20 + w.F21 + w.F22 + w.F23 + w.F24 + w.F25 + w.F26 + w.F27 + w.F28 + w.F29 + w.F30 + w.F31 + w.F32 + w.F33 + w.F34 + w.F35 + w.F36 + w.F37 + w.F38 + w.F39
}

func sumWide2(w *wide, x int) int {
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
				r[op.dst] = integer(token.Token(op.aux), get(op.x), get(op.y))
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
