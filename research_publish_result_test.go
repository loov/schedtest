package schedtest

import (
	"strings"
	"testing"
)

func TestFixedElementPublicationSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name, frame              string
		states, steps, runs, all int
	}{
		{"PublishReturned", "", 19, 28, 11, 20},
		{"PublishTuple", "", 7, 7, 2, 2},
		{"PublishScalar", "", 2, 2, 1, 1},
		{"PublishBorrow", "chooseElement", 5, 5, 2, 2},
		{"BorrowCell", "", 8, 9, 2, 2},
		{"SetupGetter", "", 3, 3, 1, 1},
		{"MixedBorrow", "chooseElement", 5, 5, 2, 2},
		{"PointerResult", "addressPair", 10, 11, 4, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			if tc.frame != "" {
				code := frameCode(t, fn, pkg.Func(tc.frame))
				checkStudyGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			}
		})
	}
	if _, err := compileFixedSetup(pkg.Func("NilBorrow")); err == nil || !strings.Contains(err.Error(), "element.go:") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
}
