package schedtest

import "testing"

func TestCompiledStackRoots(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name, helper             string
		states, steps, runs, all int
	}{
		{"StackRoots", "addDepth", 40, 64, 26, 70},
		{"StackSwapRoots", "swapElements", 40, 64, 26, 70},
		{"StackLastOwner", "readDepth", 12, 16, 6, 6},
		{"StackRootPrefix", "enterDepth", 4, 4, 1, 1},
		{"StackFixedRoots", "writeDepth", 27, 52, 26, 56},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg.Func(tc.helper))
			checkCompiledGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			switch tc.name {
			case "StackFixedRoots":
				checkFixedFixture(t, dir, "_checks/stack_fixed.go", code)
				return
			case "StackRoots":
				code = append(code, `
const swapSSA = false
func wantRootSSA(r *rootsSSA, i int, p, q addrSSA) {
	r.Stack[i].R0 = p
}
`...)
			case "StackSwapRoots":
				code = append(code, `
const swapSSA = true
func wantRootSSA(r *rootsSSA, i int, p, q addrSSA) {
	r.Stack[i].R0, r.Stack[i].R1 = p, q
}
`...)
			default:
				return
			}
			checkFixedFixture(t, dir, "_checks/stack_roots.go", code)
		})
	}
}
