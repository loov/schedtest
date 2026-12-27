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
		{"PublishScalar", 2, 2, 1, 1},
		{"PublishBorrow", 5, 5, 2, 2},
		{"BorrowCell", 8, 9, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			if tc.name == "PublishBorrow" {
				code := frameCode(t, fn, pkg.Func("chooseElement"))
				checkStudyGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			}
		})
	}
	if _, err := studyFixed(pkg.Func("NilBorrow")); err == nil || !strings.Contains(err.Error(), "element.go:") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
}
