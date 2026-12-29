package schedtest

import (
	"strings"
	"testing"
)

func TestCompiledRecursiveFrames(t *testing.T) {
	for _, tc := range []struct {
		pkg, name, helper        string
		states, steps, runs, all int
	}{
		{"structcase", "Recursion", "descend", 61, 75, 15, 15},
		{"structcase", "Trees", "twiceRec", 5, 5, 1, 1},
		{"structcase", "SwapDepths", "swapDepth", 5, 5, 1, 1},
		{"structcase", "DeepSum", "sumDepth", 18, 18, 1, 1},
		{"structcase", "StackWrite", "sumDepth", 10, 13, 5, 5},
		{"structcase", "GuardPrefix", "beforeGuard", 3, 3, 1, 1},
		{"dynamic", "recursiveFrames", "nested", 10, 13, 4, 4},
		{"dynamic", "handoffFrames", "receiveAt", 14, 23, 10, 18},
		{"dynamic", "closedFrames", "receiveAt", 4, 5, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := "internal/ssac/testdata/" + tc.pkg
			pkg := loadTestPackage(t, dir)
			fn := pkg.Func(tc.name)
			code := frameCode(t, fn, pkg.Func(tc.helper))
			if tc.name == "DeepSum" || tc.name == "Recursion" {
				inline := fixedWithModel(t, fn)
				t.Logf("Go source with model adapter: %d bytes inline, %d bytes explicit", len(inline), len(code))
				if tc.name == "DeepSum" && len(code) >= len(inline) {
					t.Fatal("shared recursive body should shrink the deep expansion")
				}
			}
			if tc.name == "Recursion" {
				checkFixedFixture(t, dir, "_checks/stack.go", code)
			} else if tc.name == "StackWrite" {
				checkFixedFixture(t, dir, "_checks/stack_write.go", code)
			} else if tc.name == "DeepSum" {
				checkFixedFixture(t, dir, "_checks/stack_depth.go", code)
			}
			checkCompiledGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
		})
	}
	pkg := loadTestPackage(t, "internal/ssac/testdata/structcase")
	for _, tc := range []struct{ name, helper string }{
		{"BadDepth", "descend"}, {"TooDeep", "descend"},
		{"Mutual", "indirect"}, {"Increasing", "wrong"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			a, err := analyze(fn, ModelConfig{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := emitFixedCalls(fn, &a, pkg.Func(tc.helper)); err == nil || !strings.Contains(err.Error(), "recursive.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
