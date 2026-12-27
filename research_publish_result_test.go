package schedtest

import (
	"strings"
	"testing"
)

func TestFixedElementPublicationSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"PublishReturned", 19, 28, 11, 20},
		{"PublishTuple", 7, 7, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	if _, err := studyFixed(pkg.Func("PublishScalar")); err == nil || !strings.Contains(err.Error(), "element.go:") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestPublished(Elements|Shared)$", ".")
}
