package schedtest

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestStudyPanicReplacement(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := studyPackage(t, dir)
	// A replacement on an ordinary return can leave the original
	// return after the new panic or the recovering defer's return.
	// Running the machine alone cannot observe that second exit.
	t.Setenv("GOFLAGS", os.Getenv("GOFLAGS")+" -vet=unreachable")
	for _, name := range []string{"LateEffect", "LateCall", "RepeatedPanic", "LatePointer", "HelperReplacement", "ConditionalReplacement"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "repanic.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("RecoverOnReturn", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("RecoverOnReturn"), 2, 2, 1, 1)
	})
	t.Run("RecoverReplacement", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("RecoverReplacement"), 1, 1, 1, 1)
	})
	for _, tc := range []struct {
		name     string
		labels   []string
		variants int
		observed string
	}{
		{"NonterminalPanic", []string{"run", "must run first"}, 1, "0"},
		{"ReplaceRecovery", []string{"run"}, 1, "0"},
		{"NestedRecover", []string{"run"}, 1, "0"},
		{"Replacement", []string{"run", "exit", "atomic.StoreInt32", "atomic.StoreInt32"}, 4, "s.W0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixedWithModel(t, pkg.Func(tc.name))
			code = fmt.Appendf(code, "var stepsSSA = %#v\nconst variantsSSA = %d\nfunc observedSSA(s worldSSA) int32 {return %s}\n", tc.labels, tc.variants, tc.observed)
			compareFixedStudy(t, dir, "repanic", code)
		})
	}
}
