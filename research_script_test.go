package schedtest

import (
	"strings"
	"testing"
)

func TestFixedScriptSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/progress"
	t.Run("Boundary", func(t *testing.T) {
		runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^Test(Script|Labels|ModelWitnesses|Changes|RecordChanges|RecordInputChanges|ModelChoices|ModelDynamicChoices)$", ".")
	})
	t.Run("NamedChoices", func(t *testing.T) {
		setTestOverlay(t, map[string]string{})
		out := runTestCommand(t, dir, "go", "test", "-count=1", "-v", "-run", "^Test(NamedChoices|DynamicChoices)$", ".")
		if strings.Count(out, "schedtest: compiled SSA runner") != 2 {
			t.Fatal(out)
		}
	})
	pkg := loadTestPackage(t, dir)
	t.Run("NamedRows", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("namedRows"), 6, 7, 4, 4)
	})
	t.Run("DynamicOptions", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("dynamicOptions"), 5, 8, 5, 5)
	})
	t.Run("SnapshotOptions", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("snapshotOptions"), 4, 7, 4, 4)
	})
	t.Run("ArrayOptions", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("arrayOptions"), 5, 7, 4, 4)
	})
	t.Run("CopyOptions", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("copyOptions"), 3, 4, 2, 2)
	})
	t.Run("ArrayAcrossPause", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("arrayAcrossPause"), 5, 6, 2, 2)
	})
	t.Run("HelperOptions", func(t *testing.T) {
		fn := pkg.Func("helperOptions")
		checkStudyGraph(t, dir, fn, frameCode(t, fn, pkg.Func("pick")), 4, 5, 2, 2, 0)
	})
	for _, tc := range []struct{ name, file string }{
		{"emptyNames", "names_test.go"},
		{"maybeEmpty", "options_test.go"},
		{"manyNames", "options_test.go"},
		{"sharedArrayDestination", "array_options_test.go"},
		{"sharedArraySource", "array_options_test.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(tc.name)); err == nil || !strings.Contains(err.Error(), tc.file+":") {
				t.Fatal(err)
			}
		})
	}
	for _, name := range []string{"Invalid", "Empty", "Dynamic"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "script.go:") {
				t.Fatal(err)
			}
		})
	}
	tests := loadTestPackage(t, "internal/modeltest")
	for _, name := range []string{"TestScriptPredicates", "TestScriptInitialPredicate", "TestScriptGeneratedPredicate", "TestScriptEntryLabel", "TestAmbiguousNames"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(tests.Func(name).AnonFuncs[0]); err != nil {
				t.Fatal(err)
			}
		})
	}
}
