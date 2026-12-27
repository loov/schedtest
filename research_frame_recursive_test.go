package schedtest

import (
	"strings"
	"testing"
)

func TestStudyRecursiveFrames(t *testing.T) {
	for _, tc := range []struct {
		pkg, name, helper        string
		states, steps, runs, all int
	}{
		{"structcase", "Recursion", "descend", 61, 75, 15, 15},
		{"structcase", "Trees", "twiceRec", 5, 5, 1, 1},
		{"dynamic", "recursiveFrames", "nested", 10, 13, 4, 4},
		{"dynamic", "handoffFrames", "receiveAt", 14, 23, 10, 18},
		{"dynamic", "closedFrames", "receiveAt", 4, 5, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := "internal/ssac/testdata/" + tc.pkg
			pkg := studyPackage(t, dir)
			fn := pkg.Func(tc.name)
			code := frameCode(t, fn, pkg.Func(tc.helper))
			checkStudyGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
		})
	}
	pkg := studyPackage(t, "internal/ssac/testdata/structcase")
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
