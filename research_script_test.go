package schedtest

import (
	"strings"
	"testing"
)

func TestFixedScriptSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/progress"
	t.Run("Boundary", func(t *testing.T) {
		studyRun(t, dir, "go", "test", "-count=1", "-run", "^Test(Script|Labels|ModelWitnesses|Changes|ModelChoices)$", ".")
	})
	t.Run("NamedChoices", func(t *testing.T) {
		guardBoundary(t, map[string]string{})
		out := studyRun(t, dir, "go", "test", "-count=1", "-v", "-run", "^TestNamedChoices$", ".")
		if !strings.Contains(out, "schedtest: compiled SSA runner") {
			t.Fatal(out)
		}
	})
	pkg := studyPackage(t, dir)
	t.Run("NamedRows", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("namedRows"), 6, 7, 4, 4)
	})
	for _, name := range []string{"mutableNames", "computedNames", "emptyNames", "partialNames"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "names_test.go:") {
				t.Fatal(err)
			}
		})
	}
	for _, name := range []string{"Invalid", "Empty", "Dynamic"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "script.go:") {
				t.Fatal(err)
			}
		})
	}
	tests := studyPackage(t, "internal/modeltest")
	for _, name := range []string{"TestScriptPredicates", "TestScriptInitialPredicate", "TestScriptGeneratedPredicate", "TestScriptEntryLabel", "TestAmbiguousNames"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(tests.Func(name).AnonFuncs[0]); err != nil {
				t.Fatal(err)
			}
		})
	}
}
