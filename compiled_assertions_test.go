package schedtest

import (
	_ "embed"
	"fmt"
	"strings"
	"testing"
)

//go:embed internal/compilertest/fixed/_checks/assert.go
var probeAssert []byte

//go:embed internal/compilertest/fixed/_checks/assert_helper.go
var probeAssertHelper []byte

//go:embed internal/compilertest/fixed/_checks/format.go
var probeFormat []byte

func TestFixedDelivery(t *testing.T) {
	const dir = "examples/channel"
	fn := fixtureSetup(t, loadTestPackage(t, dir).Func("TestDelivery"), "")
	checkFixedGraph(t, dir, fn, 9, 12, 4, 6)
}

func TestFixedAssertion(t *testing.T) {
	pkg := loadTestPackage(t, fixedDir)
	for _, name := range []string{"SharedArgs", "LateStore", "AliasArgs", "PointerArg", "HelperAliasArgs", "HelperPointerArg", "DynamicWidth", "Repeated", "NamedError"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "assert.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	fn := pkg.Func("Assert")
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	compareFixedFixture(t, fixedDir, probeAssert, code, fn)
}

func TestFixedHelperAssertions(t *testing.T) {
	pkg := fixturePackage(fixedDir)
	for _, tc := range []struct{ name, message string }{
		{"HelperArg", "inside helper"},
		{"NamedAssertion", "int8 -1 -1 true"},
		{"DurationAssertion", "int64 3 3"},
		{"HelperValues", "n=3 prior=7 ready=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixedWithModel(t, pkg(t).Func(tc.name))
			code = fmt.Appendf(code, "const messageSSA = %q\n", tc.message)
			compareFixedFixture(t, fixedDir, probeAssertHelper, code, pkg(t).Func(tc.name))
		})
	}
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
	pkg := fixturePackage(fixedDir)
	for _, name := range []string{"Width", "Precision", "Index", "AliasFormat", "AliasOperand", "Formatter", "FormatterPointer", "LocalFormat", "LoopFormat", "RepeatedQuote", "GenericFormat", "GenericOperand", "SideEffectFormat"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "format.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("Pause", func(t *testing.T) {
		compareFixedFixture(t, fixedDir, probeFormat, fixedWithModel(t, pkg(t).Func("FormatPause")), pkg(t).Func("FormatPause"))
	})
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
