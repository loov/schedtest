package schedtest

import (
	"testing"

	"golang.org/x/tools/go/ssa"
)

// Select the concrete instantiation called by the actor. Forcing a
// helper that isn't there must fail instead of testing inline code twice.
func frameCode(t *testing.T, fn, target *ssa.Function) []byte {
	t.Helper()
	if target == nil {
		t.Fatal("missing frame target")
	}
	for _, actor := range fn.AnonFuncs {
		for _, b := range actor.Blocks {
			for _, ins := range b.Instrs {
				call, ok := ins.(*ssa.Call)
				if !ok {
					continue
				}
				if f := call.Call.StaticCallee(); f != nil && f.Origin() == target {
					target = f
				}
			}
		}
	}
	a, err := analyze(fn, ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	src, err := emitFixedCalls(fn, &a, target)
	if err != nil {
		t.Fatal(err)
	}
	return appendModelFactory(fn, src)
}

func TestCompiledExplicitFrames(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name, helper             string
		states, steps, runs, all int
	}{
		{"BranchLoop", "pick", 10, 13, 4, 4},
		{"FramedCalls", "pick", 29, 36, 8, 8},
		{"ReturnElement", "pausedElement", 3, 4, 2, 2},
		{"ReturnMoved", "pausedElement", 23, 36, 14, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			code := frameCode(t, fn, pkg.Func(tc.helper))
			checkCompiledGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			if tc.name == "FramedCalls" {
				checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			}
		})
	}
	t.Run("Absent", func(t *testing.T) {
		fn := pkg.Func("BranchLoop")
		a, err := analyze(fn, ModelConfig{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := emitFixedCalls(fn, &a, pkg.Func("maybeFault")); err == nil {
			t.Fatal("accepted missing frame target")
		}
	})
	t.Run("Fault", func(t *testing.T) {
		fn := pkg.Func("FramedFault")
		compareFixedFixture(t, dir, "_checks/frame_fault.go", frameCode(t, fn, pkg.Func("maybeFault")), fn)
		compareFixedFixture(t, dir, "_checks/frame_fault.go", fixedWithModel(t, fn), fn)
	})
}

func TestCompiledSharedReturns(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("SharedReturns")
	code := frameCode(t, fn, pkg.Func("pick"))
	checkFixedFixture(t, dir, "_checks/shared.go", code)
	checkCompiledGraph(t, dir, fn, code, 35, 35, 8, 8, 0)
}
