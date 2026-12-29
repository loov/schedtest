package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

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
	compareFixedFixture(t, fixedDir, "_checks/assert.go", code, fn)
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
			compareFixedFixture(t, fixedDir, "_checks/assert_helper.go", code, pkg(t).Func(tc.name))
		})
	}
}

func TestCompiledEffects(t *testing.T) {
	const dir = "internal/ssac/testdata/effects"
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
	runGoTests(t, dir,
		"TestCompiledRuntimeFaultReplay",
		"TestCompiledClockBeforeRelease",
		"TestCompiledSetupOperandOrder",
		"TestCompiledStringAccess",
		"TestCompiledRecoverRuntimeFaults",
	)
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
		compareFixedFixture(t, fixedDir, "_checks/format.go", fixedWithModel(t, pkg(t).Func("FormatPause")), pkg(t).Func("FormatPause"))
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
	t.Run("Boundary", func(t *testing.T) {
		runGoTests(t, progressDir, "TestScript", "TestLabels", "TestModelWitnesses", "TestChanges", "TestRecordChanges", "TestRecordInputChanges", "TestModelChoices", "TestModelDynamicChoices")
	})
	t.Run("NamedChoices", func(t *testing.T) {
		setTestOverlay(t, map[string]string{})
		out := runGoTests(t, progressDir, "TestNamedChoices", "TestDynamicChoices")
		if strings.Count(out, "schedtest: compiled scenarios") != 2 {
			t.Fatal(out)
		}
	})
	pkg := fixturePackage(progressDir)
	t.Run("NamedRows", func(t *testing.T) {
		checkFixedGraph(t, progressDir, pkg(t).Func("namedRows"), 6, 7, 4, 4)
	})
	t.Run("DynamicOptions", func(t *testing.T) {
		checkFixedGraph(t, progressDir, pkg(t).Func("dynamicOptions"), 5, 8, 5, 5)
	})
	t.Run("SnapshotOptions", func(t *testing.T) {
		checkFixedGraph(t, progressDir, pkg(t).Func("snapshotOptions"), 4, 7, 4, 4)
	})
	t.Run("ArrayOptions", func(t *testing.T) {
		checkFixedGraph(t, progressDir, pkg(t).Func("arrayOptions"), 5, 7, 4, 4)
	})
	t.Run("CopyOptions", func(t *testing.T) {
		checkFixedGraph(t, progressDir, pkg(t).Func("copyOptions"), 3, 4, 2, 2)
	})
	t.Run("ArrayAcrossPause", func(t *testing.T) {
		checkFixedGraph(t, progressDir, pkg(t).Func("arrayAcrossPause"), 5, 6, 2, 2)
	})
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
