package schedtest

import (
	"strings"
	"testing"
)

func TestFixedCallsSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Multi", 20, 23, 4, 4},
		{"Ignored", 19, 25, 7, 8},
	} {
		t.Run(tc.name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all) })
	}
	for _, name := range []string{"PointerResult"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "calls.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
