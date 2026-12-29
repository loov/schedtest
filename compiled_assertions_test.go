package schedtest

import (
	"strings"
	"testing"
)

func TestFixedDelivery(t *testing.T) {
	const dir = "examples/channel"
	fn := fixtureSetup(t, loadTestPackage(t, dir).Func("TestDelivery"), "")
	checkFixedGraph(t, dir, fn, 9, 12, 4, 6)
}

func TestCompiledEffects(t *testing.T) {
	const dir = "internal/compilertest/effects"
	// A fallback would silently compare two managed executions. Keep
	// the fixture eligible for fixed emission as it grows.
	pkg := loadTestPackage(t, dir)
	roots := setupRoots(pkg)
	if len(roots) == 0 {
		t.Fatal("missing specialization fixtures")
	}
	for _, fn := range roots {
		if _, err := compileFixedSetup(fn); err != nil {
			t.Errorf("%s: %v", fn, err)
		}
	}
}

func TestFixedFormat(t *testing.T) {
	modelPkg := fixturePackage(modelDir)
	for name, row := range map[string]string{"Errno": "fmt formats an errno with its verb", "WrongVerb": "fmt names a named type in a verb error", "Extra": "fmt names a named type without a verb"} {
		t.Run(name, func(t *testing.T) {
			checkFixedGraph(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestGoBehavior"), row), 1, 1, 1, 1)
		})
	}
}

func TestFixedFormatNames(t *testing.T) {
	const dir = boundaryDir + "/formatnames"
	// A managed fallback would no longer exercise private identifiers
	// in generated formatting expressions.
	roots := setupRoots(loadTestPackage(t, dir))
	if len(roots) == 0 {
		t.Fatal("no formatting setups")
	}
	for _, fn := range roots {
		if _, err := compileFixedSetup(fn); err != nil {
			t.Fatal(err)
		}
	}
	runGoTests(t, dir, "TestCaseNames", "TestNames")
}

func TestFixedScript(t *testing.T) {
	pkg := fixturePackage(progressDir)
	t.Run("HelperOptions", func(t *testing.T) {
		fn := pkg(t).Func("helperOptions")
		checkCompiledGraph(t, progressDir, fn, frameCode(t, fn, pkg(t).Func("pick")), 4, 5, 2, 2, 0)
	})
	for _, tc := range []struct{ name, file string }{
		{"emptyNames", "names_test.go"},
		{"maybeEmpty", "options_test.go"},
		{"manyNames", "options_test.go"},
		{"sharedArrayDestination", "array_options_test.go"},
		{"sharedArraySource", "array_options_test.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(tc.name)); err == nil || !strings.Contains(err.Error(), tc.file+":") {
				t.Fatal(err)
			}
		})
	}
	for _, name := range []string{"Invalid", "Empty", "Dynamic"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "script.go:") {
				t.Fatal(err)
			}
		})
	}
	tests := fixturePackage(modelDir)
	for _, name := range []string{"TestScriptPredicates", "TestScriptInitialPredicate", "TestScriptGeneratedPredicate", "TestScriptEntryLabel", "TestAmbiguousNames"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(fixtureSetup(t, tests(t).Func(name), "")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
