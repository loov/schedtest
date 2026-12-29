package flow

import (
	"slices"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestCountedLoops(t *testing.T) {
	for _, tc := range []struct {
		name, loop string
		all        bool
	}{
		{"range", "i := range 3", true},
		{"for", "i := 0; i < 3; i++", true},
		{"offset", "i := 1; i < 3; i++", false},
		{"stride", "i := 0; i < 3; i += 2", false},
		{"inclusive", "i := 0; i <= 3; i++", false},
		{"short", "i := 0; i < 2; i++", false},
		{"unknown", "i := range n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := buildSSA(t, "func sum(n int) int { s := 0; for "+tc.loop+" { s += i }; return s }").Func("sum")
			control := AnalyzeControl(fn, func(*ssa.Function) bool { return false })
			if len(control.Loops) != 1 {
				t.Fatalf("got %d loops, want one", len(control.Loops))
			}
			loop, ok := control.Loops[0].Count(3, func(v ssa.Value) int64 {
				if k, ok := v.(*ssa.Const); ok {
					return k.Int64()
				}
				return -1
			})
			if ok != tc.all {
				t.Fatalf("got counted loop %t, want %t", ok, tc.all)
			}
			if !ok {
				return
			}
			if loop.Result(loop.Counter) {
				t.Fatal("counter is not a reduction result")
			}
			if !loop.Body[loop.Test] || !loop.Body[loop.Phi.Block()] {
				t.Fatal("counter or test outside loop")
			}
		})
	}
}

func TestDeciders(t *testing.T) {
	pkg := buildSSA(t, `
func fail() {}
func run(a, b bool) int {
	if a {
		if b { panic(1) }
		fail()
		return 0
	}
	return 1
}`)
	fn := pkg.Func("run")
	first := fn.Blocks[0]
	abort, normal := first.Succs[0], first.Succs[1]
	for _, fatal := range []bool{false, true} {
		control := AnalyzeControl(fn, func(f *ssa.Function) bool {
			return fatal && f == pkg.Func("fail")
		})
		if control.Dies[abort] != fatal || control.Dies[normal] || control.Dies[first] {
			t.Fatalf("incorrect termination facts for fatal=%t", fatal)
		}
		for range 2 {
			var got []*ssa.If
			control.Deciders(normal, nil, func(x *ssa.If) { got = append(got, x) })
			var want []*ssa.If
			if !fatal {
				want = []*ssa.If{EndingIf(first)}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("fatal=%t got %v, want %v", fatal, got, want)
			}
		}
	}
}
