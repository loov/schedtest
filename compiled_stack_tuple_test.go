package schedtest

import "testing"

func TestCompiledStackTuple(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"StackTupleCallers", 112, 196, 86, 3432},
		{"StackDiscardTuple", 7, 7, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg.Func("tupleDepth"))
			checkCompiledGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			checkFixedFixture(t, dir, "_checks/stack_tuple.go", code)
		})
	}
}
