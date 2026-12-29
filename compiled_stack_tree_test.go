package schedtest

import (
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestCompiledStackTree(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name, helper, fixture    string
		states, steps, runs, all int
	}{
		{"Trees", "twiceRec", "_checks/stack_tree.go", 5, 5, 1, 1},
		{"DeepTree", "twiceRec", "_checks/deep_tree.go", 66, 66, 1, 1},
		{"StackTreeChoice", "foldTree", "_checks/stack_tree_choice.go", 47, 68, 25, 27},
		{"StackTreeRoots", "treeEnds", "_checks/tree_roots.go", 84, 144, 62, 924},
		{"StackTreePrivate", "consumeTree", "_checks/tree_private.go", 3, 3, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg.Func(tc.helper))
			checkCompiledGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			checkFixedFixture(t, dir, tc.fixture, code)
		})
	}
}

// The first self call decreases the depth by one. The second keeps
// it or skips zero. Report that call in both layouts.
func TestCompiledSiblingDiagnostic(t *testing.T) {
	pkg := loadTestPackage(t, "internal/ssac/testdata/structcase")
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
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		setup string
		steps int
	}{
		{"DeepTreeRoots", 34},
		{"ForwardTreeRoot", 18},
	} {
		t.Run(tc.setup, func(t *testing.T) {
			fn := pkg.Func(tc.setup)
			checkFixedGraph(t, dir, fn, tc.steps, tc.steps, 1, 1)
			code := frameCode(t, fn, pkg.Func("treeEnds"))
			checkCompiledGraph(t, dir, fn, code, tc.steps, tc.steps, 1, 1, 0)
		})
	}
}
