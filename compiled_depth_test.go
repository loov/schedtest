package schedtest

import (
	"testing"

	"github.com/loov/schedtest/internal/compiler/flow"
	"golang.org/x/tools/go/ssa"
)

// A recursive helper should have a single SSA body regardless of the
// number of branches or the argument at its first call.
func TestCompiledDepthAnalysis(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct{ setup, helper string }{
		{"Trees", "twiceRec"},
		{"DeepTree", "twiceRec"},
		{"DeepSum", "sumDepth"},
		{"StackTreeChoice", "foldTree"},
		{"Recursion", "descend"},
		{"StackTreeRoots", "treeEnds"},
		{"SilentTree", "silentChild"},
		{"SilentRoot", "silentRoot"},
		{"MixedExitDepths", "mixedExit"},
		{"ChosenExit", "chooseExit"},
		{"ChannelTree", "twiceRec"},
		{"PointerDepth", "rotateDepth"},
		{"PointerResults", "crossDepth"},
		{"DeepTreeRoots", "treeEnds"},
		{"ForwardTreeRoot", "treeEnds"},
		{"GuardPrefix", "beforeGuard"},
	} {
		t.Run(tc.setup, func(t *testing.T) {
			fn, target := pkg(t).Func(tc.setup), pkg(t).Func(tc.helper)
			cfg, err := typedSettings(fn, false)
			if err != nil {
				t.Fatal(err)
			}
			visits := 0
			order := cfg.Operands
			cfg.Operands = func(f *ssa.Function) (*flow.Order, error) {
				if f == target {
					visits++
				}
				return order(f)
			}
			if _, err := cfg.Machine(fn); err != nil {
				t.Fatal(err)
			}
			if visits != 1 {
				t.Fatalf("analyzed %v %d times", target, visits)
			}
		})
	}
}
