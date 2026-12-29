package schedtest

import (
	_ "embed"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

//go:embed internal/compilertest/structcase/_checks/deep_tree.go
var probeDeepTree []byte

//go:embed internal/compilertest/structcase/_checks/stack_callers.go
var probeStackCallers []byte

//go:embed internal/compilertest/structcase/_checks/stack_choice.go
var probeStackChoice []byte

//go:embed internal/compilertest/structcase/_checks/stack_consumed.go
var probeStackConsumed []byte

//go:embed internal/compilertest/structcase/_checks/stack_fixed.go
var probeStackFixed []byte

//go:embed internal/compilertest/structcase/_checks/stack_mixed.go
var probeStackMixed []byte

//go:embed internal/compilertest/structcase/_checks/stack_pointer_callers.go
var probeStackPointerCallers []byte

//go:embed internal/compilertest/structcase/_checks/stack_private.go
var probeStackPrivate []byte

//go:embed internal/compilertest/structcase/_checks/stack_private_callers.go
var probeStackPrivateCallers []byte

//go:embed internal/compilertest/structcase/_checks/stack_publish.go
var probeStackPublish []byte

//go:embed internal/compilertest/structcase/_checks/stack_result.go
var probeStackResult []byte

//go:embed internal/compilertest/structcase/_checks/stack_roots.go
var probeStackRoots []byte

//go:embed internal/compilertest/structcase/_checks/stack_tree.go
var probeStackTree []byte

//go:embed internal/compilertest/structcase/_checks/stack_tree_choice.go
var probeStackTreeChoice []byte

//go:embed internal/compilertest/structcase/_checks/stack_tuple.go
var probeStackTuple []byte

//go:embed internal/compilertest/structcase/_checks/tree_private.go
var probeTreePrivate []byte

//go:embed internal/compilertest/structcase/_checks/tree_roots.go
var probeTreeRoots []byte

func TestCompiledStackRoots(t *testing.T) {
	pkg := fixturePackage(structDir)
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
			fn := pkg(t).Func(tc.name)
			checkFixedGraph(t, structDir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg(t).Func(tc.helper))
			checkCompiledGraph(t, structDir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			switch tc.name {
			case "StackFixedRoots":
				checkFixedFixture(t, structDir, probeStackFixed, code)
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
			checkFixedFixture(t, structDir, probeStackRoots, code)
		})
	}
}

func TestCompiledStackCallers(t *testing.T) {
	pkg := fixturePackage(structDir)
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
			fn := pkg(t).Func(tc.name)
			checkFixedGraph(t, structDir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg(t).Func(tc.helper))
			checkCompiledGraph(t, structDir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			if tc.name == "StackPointerCallers" {
				checkFixedFixture(t, structDir, probeStackPointerCallers, code)
				return
			}
			if tc.name == "StackPrivateCallers" {
				checkFixedFixture(t, structDir, probeStackPrivateCallers, code)
				return
			}
			code = fmt.Appendf(code, "const firstSSA, secondSSA = %d, %d\n", tc.first, tc.second)
			checkFixedFixture(t, structDir, probeStackCallers, code)
		})
	}
}

func TestCompiledStackChoice(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("StackChoice")
	checkFixedGraph(t, structDir, fn, 16, 18, 3, 3)
	code := frameCode(t, fn, pkg.Func("sumDepth"))
	checkCompiledGraph(t, structDir, fn, code, 16, 18, 3, 3, 0)
	checkFixedFixture(t, structDir, probeStackChoice, code)
}

func TestCompiledConsumedChoice(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("StackConsumedChoice")
	checkFixedGraph(t, structDir, fn, 17, 17, 3, 3)
	code := frameCode(t, fn, pkg.Func("sumDepth"))
	checkCompiledGraph(t, structDir, fn, code, 17, 17, 3, 3, 0)
	checkFixedFixture(t, structDir, probeStackConsumed, code)
}

func TestCompiledPrivateStack(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct {
		name                     string
		fixture                  []byte
		states, steps, runs, all int
	}{
		{"StackPrivate", probeStackPrivate, 8, 10, 3, 3},
		{"StackMixed", probeStackMixed, 40, 64, 26, 70},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg(t).Func(tc.name)
			checkFixedGraph(t, structDir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg(t).Func("privateDepth"))
			checkCompiledGraph(t, structDir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			checkFixedFixture(t, structDir, tc.fixture, code)
		})
	}
}

func TestCompiledStackResult(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("StackResult")
	checkFixedGraph(t, structDir, fn, 60, 100, 42, 252)
	code := frameCode(t, fn, pkg.Func("resultDepth"))
	checkCompiledGraph(t, structDir, fn, code, 60, 100, 42, 252, 0)
	checkFixedFixture(t, structDir, probeStackResult, code)
}

func TestCompiledStackTree(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct {
		name, helper             string
		fixture                  []byte
		states, steps, runs, all int
	}{
		{"Trees", "twiceRec", probeStackTree, 5, 5, 1, 1},
		{"DeepTree", "twiceRec", probeDeepTree, 66, 66, 1, 1},
		{"StackTreeChoice", "foldTree", probeStackTreeChoice, 47, 68, 25, 27},
		{"StackTreeRoots", "treeEnds", probeTreeRoots, 84, 144, 62, 924},
		{"StackTreePrivate", "consumeTree", probeTreePrivate, 3, 3, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg(t).Func(tc.name)
			checkFixedGraph(t, structDir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg(t).Func(tc.helper))
			checkCompiledGraph(t, structDir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			checkFixedFixture(t, structDir, tc.fixture, code)
		})
	}
}

// The first self call decreases the depth by one. The second keeps
// it or skips zero. Report that call in both layouts.
func TestCompiledSiblingDiagnostic(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	for _, tc := range []struct{ setup, helper, site string }{
		{"NondecreasingSibling", "stuckRight", "sibling.go:42:"},
		{"SkipZeroSibling", "skipZero", "skip.go:17:"},
	} {
		fn, helper := pkg.Func(tc.setup), pkg.Func(tc.helper)
		if fn == nil || helper == nil {
			t.Fatal("missing recursive fixture", tc.setup)
		}
		for mode, frame := range map[string]*ssa.Function{"inline": nil, "explicit": helper} {
			t.Run(tc.setup+"/"+mode, func(t *testing.T) {
				a, err := analyze(fn, ModelConfig{})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := emitFixedCalls(fn, &a, frame); err == nil || !strings.Contains(err.Error(), tc.site) {
					t.Fatalf("want the second call at %s got %v", tc.site, err)
				}
			})
		}
	}
}

func TestCompiledDeepTreeRoots(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct {
		setup string
		steps int
	}{
		{"DeepTreeRoots", 34},
		{"ForwardTreeRoot", 18},
	} {
		t.Run(tc.setup, func(t *testing.T) {
			fn := pkg(t).Func(tc.setup)
			checkFixedGraph(t, structDir, fn, tc.steps, tc.steps, 1, 1)
			code := frameCode(t, fn, pkg(t).Func("treeEnds"))
			checkCompiledGraph(t, structDir, fn, code, tc.steps, tc.steps, 1, 1, 0)
		})
	}
}

func TestCompiledStackTuple(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"StackTupleCallers", 112, 196, 86, 3432},
		{"StackDiscardTuple", 7, 7, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg(t).Func(tc.name)
			checkFixedGraph(t, structDir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg(t).Func("tupleDepth"))
			checkCompiledGraph(t, structDir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			checkFixedFixture(t, structDir, probeStackTuple, code)
		})
	}
}

func TestCompiledPublishDepth(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("PublishDepth")
	checkFixedGraph(t, structDir, fn, 8, 10, 4, 4)
	code := frameCode(t, fn, pkg.Func("pickDepth"))
	checkCompiledGraph(t, structDir, fn, code, 8, 10, 4, 4, 0)
	checkFixedFixture(t, structDir, probeStackPublish, code)
}
