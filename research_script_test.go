package schedtest

import (
	"strings"
	"testing"
)

func TestFixedScriptSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/progress"
	t.Run("Boundary", func(t *testing.T) {
		studyRun(t, dir, "go", "test", "-count=1", "-run", "^Test(Script|Labels|ModelWitnesses|Changes)$", ".")
	})
	pkg := studyPackage(t, dir)
	for _, name := range []string{"Invalid", "Empty", "Dynamic"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "script.go:") {
				t.Fatal(err)
			}
		})
	}
	tests := studyPackage(t, "internal/modeltest")
	for _, name := range []string{"TestScriptPredicates", "TestScriptInitialPredicate", "TestScriptGeneratedPredicate"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(tests.Func(name).AnonFuncs[0]); err != nil {
				t.Fatal(err)
			}
		})
	}
}
