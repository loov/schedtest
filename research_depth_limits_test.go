package schedtest

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestStudyGuardedTree(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	fn := pkg.Func("GuardedTree")
	// Depths zero, one and two visit one, three and seven calls.
	checkFixedGraph(t, dir, fn, 13, 15, 3, 3)
	code := frameCode(t, fn, pkg.Func("guardedTree"))
	checkStudyGraph(t, dir, fn, code, 13, 15, 3, 3, 0)
}

func TestStudyDepthLimits(t *testing.T) {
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
	// to five loop instructions, three branches and four leaves. Each
	// branch costs ten. An explicit leaf needs an extra jump.
	// Fill the remaining budget with one-step calls outside the loop
	// to catch an error of even one instruction in either layout.
	const budget = 1 << 20
	const inlineCost = 5 + 3*10 + 4*5
	const explicitCost = 5 + 3*10 + 4*6
	for _, cost := range []int{inlineCost, explicitCost} {
		n := (budget-2)/cost - 2
		left := budget - 2 - (n+2)*cost
		for steps := left - 1; steps <= left+1; steps++ {
			tc := test{
				name:   fmt.Sprintf("TreeLoop%dSteps%d", n, steps),
				helper: "twiceRec",
				body:   fmt.Sprintf("for i := 0; i < %d; i++ { twiceRec(a, 2) }\n", n) + strings.Repeat("a.Step(\"after\")\n", steps),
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
				_, err := boundaryMachine(fn, mode.frame, nil)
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

func TestStudyReturnGuard(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	fn := pkg.Func("ReturnGuard")
	checkFixedGraph(t, dir, fn, 3, 3, 1, 1)
	code := frameCode(t, fn, pkg.Func("depthFlag"))
	checkStudyGraph(t, dir, fn, code, 3, 3, 1, 1, 0)
}
