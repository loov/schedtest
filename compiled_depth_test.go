package schedtest

import (
	_ "embed"
	"fmt"
	"go/types"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/ssac"
	"golang.org/x/tools/go/ssa"
)

//go:embed internal/compilertest/structcase/_checks/depth_access.go
var probeDepthAccess []byte

//go:embed internal/compilertest/structcase/_checks/pointer_depth.go
var probePointerDepth []byte

//go:embed internal/compilertest/structcase/_checks/pointer_depth_results.go
var probePointerDepthResults []byte

func TestCompiledDepthAccess(t *testing.T) {
	pkg := fixturePackage(structDir)
	t.Run("SilentTree", func(t *testing.T) {
		fn := pkg(t).Func("SilentTree")
		code := frameCode(t, fn, pkg(t).Func("silentChild"))
		checkFixedFixture(t, structDir, probeDepthAccess, code)
		checkCompiledGraph(t, structDir, fn, code, 10, 13, 5, 5, 0)
	})
	t.Run("ChannelTree", func(t *testing.T) {
		fn := pkg(t).Func("ChannelTree")
		code := frameCode(t, fn, pkg(t).Func("twiceRec"))
		checkCompiledGraph(t, structDir, fn, code, 11, 11, 1, 1, 0)
	})
}

// Every expanded invocation asks for operand order exactly once. Count
// those visits before source generation, which already shared bodies
// when analysis still followed every path through the tree.
func TestCompiledDepthAnalysis(t *testing.T) {
	pkg := fixturePackage(structDir)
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
			fn, target := pkg(t).Func(tc.setup), pkg(t).Func(tc.helper)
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

func TestCompiledGuardedTree(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("GuardedTree")
	// Depths zero, one and two visit one, three and seven calls.
	checkFixedGraph(t, structDir, fn, 13, 15, 3, 3)
	code := frameCode(t, fn, pkg.Func("guardedTree"))
	checkCompiledGraph(t, structDir, fn, code, 13, 15, 3, 3, 0)
}

func TestCompiledDepthLimits(t *testing.T) {
	// Work counts the whole helper at every invocation, even at depth
	// zero. Give the 25-instruction tree 999 more debug references so
	// the 65,536 budget holds exactly 64 calls. Depth five uses 63.
	src := fmt.Appendf(nil, `package structcase

import st "github.com/loov/schedtest"

func chargedTree(a *st.Actor, n int) int {
	if n == 0 {
		%s
		a.Step("leaf")
		return 1
	}
	return chargedTree(a, n-1) + chargedTree(a, n-1)
}

func splitExit(a *st.Actor, n int) int {
	if n == 0 {
		if a.Choose("base", 2) == 0 {
			a.Step("low")
			return 2
		}
		a.Step("high")
		return 3
	}
	a.Step("branch")
	return n + splitExit(a, n-1) + splitExit(a, n-1)
}
`, strings.Repeat("_ = n\n", 1024-25))

	const expansion = "helper expansion exceeds budget"
	const loop = "loop exceeds instruction budget"
	type test struct {
		name, helper, body string
		inline, explicit   string
	}
	cases := []test{
		{"Work63", "chargedTree", "chargedTree(a, 5)", "", ""},
		{"Work64", "chargedTree", "chargedTree(a, 0); chargedTree(a, 5)", "", ""},
		{"Work65", "chargedTree", "chargedTree(a, 0); chargedTree(a, 0); chargedTree(a, 5)", expansion, expansion},
		{"Work65Last", "chargedTree", "chargedTree(a, 5); chargedTree(a, 0); chargedTree(a, 0)", expansion, expansion},
		{"WorkChoice64", "chargedTree", `chargedTree(a, 0); chargedTree(a, a.Choose("depth", 6))`, "", ""},
		{"WorkChoice66", "chargedTree", `chargedTree(a, a.Choose("depth", 6)); chargedTree(a, 1)`, expansion, expansion},
		// The maximum depth includes the leaf call. Previous calls in
		// the same actor add work without increasing the current depth.
		{"Depth31", "sumDepth", "sumDepth(a, 0); sumDepth(a, 30)", "", ""},
		{"Depth32", "sumDepth", "sumDepth(a, 0); sumDepth(a, 31)", "", ""},
		{"Depth33", "sumDepth", "sumDepth(a, 32)", expansion, expansion},
	}
	// The loop proof charges two outside instructions and N+2 visits
	// to five loop instructions and the expanded helper. Fill the
	// remaining budget with one-step calls outside the loop to catch
	// an error of even one instruction in either layout.
	const budget = 1 << 20
	addLoop := func(name, helper string, depth, inlineCost, explicitCost int) {
		for _, cost := range slices.Compact([]int{inlineCost, explicitCost}) {
			n := (budget-2)/cost - 2
			left := budget - 2 - (n+2)*cost
			body := fmt.Sprintf("for i := 0; i < %d; i++ { %s(a, %d) }\n", n, helper, depth)
			for steps := left - 1; steps <= left+1; steps++ {
				tc := test{
					name:   fmt.Sprintf("%sLoop%dSteps%d", name, n, steps),
					helper: helper,
					body:   body + strings.Repeat("a.Step(\"after\")\n", steps),
				}
				if 2+(n+2)*inlineCost+steps > budget {
					tc.inline = loop
				}
				if 2+(n+2)*explicitCost+steps > budget {
					tc.explicit = loop
				}
				cases = append(cases, tc)
			}
		}
	}
	// Three branches and four leaves. An explicit leaf needs an extra jump.
	addLoop("Tree", "twiceRec", 2, 5+3*10+4*5, 5+3*10+4*6)

	// Both layouts keep the branch at depth zero. Each leaf costs
	// nine instructions including the removed guard and both base
	// returns. Each call becomes a jump and a result marker. Count
	// both for the outer call and one extra per recursive edge.
	const exitCost = 5 + 2 + 3*(18+1) + 9
	addLoop("Exit", "chooseExit", 3, exitCost, exitCost)

	// With one child the retained leaf pays for the only leaf.
	// With two, the summary must charge every omitted leaf too.
	const splitCost = 5 + 2 + 7*(17+2) + 8*9
	addLoop("Split", "splitExit", 3, splitCost, splitCost)
	for _, tc := range cases {
		src = fmt.Appendf(src, `
func %s(s *st.Scenario) {
	s.Go("caller", func(a *st.Actor) {
		%s
	})
}
`, tc.name, tc.body)
	}
	pkg := depthPackage(t, src)
	for _, tc := range cases {
		fn, helper := pkg.Func(tc.name), pkg.Func(tc.helper)
		if fn == nil || helper == nil {
			t.Fatal("missing recursive fixture", tc.name)
		}
		for _, mode := range []struct {
			name  string
			frame *ssa.Function
			want  string
		}{{"inline", nil, tc.inline}, {"explicit", helper, tc.explicit}} {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				_, err := compileFixedMachine(fn, mode.frame)
				if mode.want == "" {
					if err != nil {
						t.Fatal(err)
					}
				} else if err == nil || !strings.Contains(err.Error(), ".go:") || !strings.Contains(err.Error(), mode.want) {
					t.Fatalf("want source diagnostic for %q, got %v", mode.want, err)
				}
			})
		}
	}
}

func TestCompiledReturnGuard(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("ReturnGuard")
	checkFixedGraph(t, structDir, fn, 3, 3, 1, 1)
	code := frameCode(t, fn, pkg.Func("depthFlag"))
	checkCompiledGraph(t, structDir, fn, code, 3, 3, 1, 1, 0)
}

func TestCompiledPointerDepth(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("PointerDepth")
	for _, tc := range []struct {
		name   string
		code   []byte
		shared bool
	}{
		{"expanded", fixedWithModel(t, fn), false},
		{"framed", frameCode(t, fn, pkg.Func("rotateDepth")), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedFixture(t, structDir, probePointerDepth, fmt.Appendf(tc.code, "\nconst sharedSSA = %t\n", tc.shared))
			checkCompiledGraph(t, structDir, fn, tc.code, 112, 116, 15, 15, 0)
		})
	}
}

func TestCompiledPointerResults(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("PointerResults")
	code := frameCode(t, fn, pkg.Func("crossDepth"))
	checkFixedFixture(t, structDir, probePointerDepthResults, code)
	checkCompiledGraph(t, structDir, fn, code, 32, 38, 10, 10, 0)
	checkFixedGraph(t, structDir, fn, 32, 38, 10, 10)
}
