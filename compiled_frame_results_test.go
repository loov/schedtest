package schedtest

import "testing"

func TestCompiledFrameResults(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name, helper             string
		states, steps, runs, all int
	}{
		{"Multi", "double", 20, 23, 4, 4},
		{"Ignored", "split", 19, 25, 7, 8},
		{"ReturnPair", "chooseElement", 12, 13, 4, 4},
		{"Records", "forward", 11, 14, 4, 4},
		{"RecordLoop", "bump", 3, 3, 1, 1},
		{"FrameAddresses", "orderElements", 7, 9, 4, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			code := frameCode(t, fn, pkg.Func(tc.helper))
			checkCompiledGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			if tc.name == "FrameAddresses" {
				checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			}
		})
	}
	t.Run("Fault", func(t *testing.T) {
		fn := pkg.Func("FramePairFault")
		compareFixedFixture(t, dir, "_checks/frame_fault.go", frameCode(t, fn, pkg.Func("pairFault")), fn)
		compareFixedFixture(t, dir, "_checks/frame_fault.go", fixedWithModel(t, fn), fn)
	})
	t.Run("ClosureResult", func(t *testing.T) {
		fn := pkg.Func("Closures")
		a, err := analyze(fn, ModelConfig{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := emitFixedCalls(fn, &a, pkg.Func("counter")); err == nil {
			t.Fatal("accepted a closure in a return register")
		}
	})
}
