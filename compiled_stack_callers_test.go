package schedtest

import (
	"fmt"
	"testing"
)

func TestCompiledStackCallers(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name, helper             string
		first, second            int
		states, steps, runs, all int
	}{
		{"StackCallers", "sumDepth", 2, 3, 57, 97, 44, 110},
		{"StackZeroFirst", "sumDepth", 0, 2, 6, 6, 1, 1},
		{"StackZeroSecond", "sumDepth", 2, 0, 6, 6, 1, 1},
		{"StackPointerCallers", "resultDepth", 1, 2, 112, 196, 86, 3432},
		{"StackPrivateCallers", "resultDepth", 1, 2, 7, 7, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg.Func(tc.helper))
			checkCompiledGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			if tc.name == "StackPointerCallers" {
				checkFixedFixture(t, dir, "_checks/stack_pointer_callers.go", code)
				return
			}
			if tc.name == "StackPrivateCallers" {
				checkFixedFixture(t, dir, "_checks/stack_private_callers.go", code)
				return
			}
			code = fmt.Appendf(code, "const firstSSA, secondSSA = %d, %d\n", tc.first, tc.second)
			checkFixedFixture(t, dir, "_checks/stack_callers.go", code)
		})
	}
}

func TestCompiledStackChoice(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("StackChoice")
	checkFixedGraph(t, dir, fn, 16, 18, 3, 3)
	code := frameCode(t, fn, pkg.Func("sumDepth"))
	checkCompiledGraph(t, dir, fn, code, 16, 18, 3, 3, 0)
	checkFixedFixture(t, dir, "_checks/stack_choice.go", code)
}

func TestCompiledConsumedChoice(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("StackConsumedChoice")
	checkFixedGraph(t, dir, fn, 17, 17, 3, 3)
	code := frameCode(t, fn, pkg.Func("sumDepth"))
	checkCompiledGraph(t, dir, fn, code, 17, 17, 3, 3, 0)
	checkFixedFixture(t, dir, "_checks/stack_consumed.go", code)
}
