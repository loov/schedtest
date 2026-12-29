package schedtest

import "testing"

func TestCompiledPrivateStack(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name, fixture            string
		states, steps, runs, all int
	}{
		{"StackPrivate", "_checks/stack_private.go", 8, 10, 3, 3},
		{"StackMixed", "_checks/stack_mixed.go", 40, 64, 26, 70},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg.Func("privateDepth"))
			checkCompiledGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			checkFixedFixture(t, dir, tc.fixture, code)
		})
	}
}
