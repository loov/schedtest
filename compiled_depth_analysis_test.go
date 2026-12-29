package schedtest

import (
	"go/types"
	"testing"

	"github.com/loov/schedtest/internal/ssac"
	"golang.org/x/tools/go/ssa"
)

// Every expanded invocation asks for operand order exactly once. Count
// those visits before source generation, which already shared bodies
// when analysis still followed every path through the tree.
func TestCompiledDepthAnalysis(t *testing.T) {
	pkg := loadTestPackage(t, "internal/ssac/testdata/structcase")
	for _, tc := range []struct {
		setup, helper  string
		inline, framed int
	}{
		{"Trees", "twiceRec", 7, 3},
		{"DeepTree", "twiceRec", 1 + 127, 1 + 3},
		{"DeepSum", "sumDepth", 17, 2},
		{"StackTreeChoice", "foldTree", 7, 3},
		{"Recursion", "descend", 4, 2},
		{"StackTreeRoots", "treeEnds", 7, 7},
		{"SilentTree", "silentChild", 15, 7},
		{"SilentRoot", "silentRoot", 63, 15},
		{"MixedExitDepths", "mixedExit", 2 + 5, 2 + 3},
		{"ChosenExit", "chooseExit", 4, 3},
		{"ChannelTree", "twiceRec", 15, 15},
		{"PointerDepth", "rotateDepth", 9 + 2, 6 + 2},
		{"PointerResults", "crossDepth", 6, 5},
		{"DeepTreeRoots", "treeEnds", 63, 15},
		{"ForwardTreeRoot", "treeEnds", 31 + 1, 31 + 1},
		{"GuardPrefix", "beforeGuard", 2, 2},
	} {
		t.Run(tc.setup, func(t *testing.T) {
			fn, target := pkg.Func(tc.setup), pkg.Func(tc.helper)
			if fn == nil || target == nil {
				t.Fatal("missing recursive setup or frame target")
			}
			a, err := analyze(fn, ModelConfig{})
			if err != nil {
				t.Fatal(err)
			}
			p := &program{analysis: a}
			for _, mode := range []struct {
				frame *ssa.Function
				want  int
			}{{nil, tc.inline}, {target, tc.framed}} {
				visits := 0
				order := func(f *ssa.Function) (map[*ssa.BasicBlock][]ssa.Instruction, []ssa.Instruction) {
					if f == target {
						visits++
					}
					return fixedOperands(f)
				}
				_, err := ssac.Fixed(fn, ssac.FixedConfig{
					Invariant: a.invariant,
					Frame:     mode.frame,
					Operands:  order,
					Source:    p.sourceAt,
					PanicType: func(t types.Type) string { return p.writeType(t, true) },
					Intrinsic: func(f *ssa.Function) bool { return intrinsicOf(f) != nil },
				})
				if err != nil {
					t.Fatal(err)
				}
				if visits != mode.want {
					t.Errorf("explicit=%t: expanded %d calls, want %d", mode.frame != nil, visits, mode.want)
				}
			}
		})
	}
}
