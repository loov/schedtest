package schedtest

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixedCase(t *testing.T) {
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, caseDir, "TestGridShared") })
	t.Run("RowBounds", func(t *testing.T) { setTestOverlay(t, map[string]string{}); runGoTests(t, caseDir, "TestRowBounds") })
	pkg := fixturePackage(caseDir)
	for _, tc := range []struct{ name, inputs string }{
		{"Pick", "inputs"}, {"Conditional", "inputs"}, {"Grid", "grids"}, {"DynamicRow", "grids"},
	} {
		name := tc.name
		t.Run(name, func(t *testing.T) {
			code, err := compileFixedSetup(pkg(t).Func(name))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar setupSSA = %s\nvar expectedSSA = expected%s\nvar casesSSA = %s\n", name, name, tc.inputs)
			runFixedFixture(t, caseDir, filepath.Join(caseDir, "_checks/input.go"), code, pkg(t).Func(name))
		})
	}
	for _, name := range []string{"UnknownPlane", "EmptyRow", "Oversize", "PointerRow"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "array.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedCaseChannel(t *testing.T) {
	t.Run("Boundary", func(t *testing.T) {
		runGoTests(t, caseDir, "TestChannelSize", "TestModelPipeShared")
	})
	pkg := fixturePackage(caseDir)
	t.Run("Alias", func(t *testing.T) {
		setTestOverlay(t, map[string]string{})
		runGoTests(t, caseDir, "TestChannelAlias", "TestPipeShared")
	})
	for _, name := range []string{"Pipe", "Drain"} {
		t.Run(name, func(t *testing.T) {
			code, err := compileFixedSetup(pkg(t).Func(name))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar setupSSA = %s\nvar expectedSSA = expected%s\nvar casesSSA = pipes\n", name, name)
			runFixedFixture(t, caseDir, filepath.Join(caseDir, "_checks/input.go"), code, pkg(t).Func(name))
		})
	}
	t.Run("QueueHistory", func(t *testing.T) {
		code, err := compileFixedSetup(pkg(t).Func("QueueHistory"))
		if err != nil {
			t.Fatal(err)
		}
		compareFixedFixture(t, caseDir, "_checks/queue_history.go", code, pkg(t).Func("QueueHistory"))
	})
	t.Run("History", func(t *testing.T) {
		fn := fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestChannelWaitHistory"), "")
		code, err := compileFixedSetup(fn)
		if err != nil {
			t.Fatal(err)
		}
		checkFixedFixture(t, modelDir, "_checks/case_channel.go", code)
	})
}

func TestCompiledLocalCase(t *testing.T) {
	// Require the source diagnostics from fixed generation separately.
	// Run can use managed frames for both of these cases.
	setups := loadTestPackage(t, caseDir).Func("frameCases").AnonFuncs
	if len(setups) != 2 {
		t.Fatal("expected two frame cases")
	}
	for _, setup := range setups {
		if _, err := compileFixedSetup(setup); err == nil || !strings.Contains(err.Error(), "local_test.go:") {
			t.Errorf("%s: missing fixed layout diagnostic: %v", setup, err)
		}
	}
	runGoTests(t, caseDir, "TestModelLocal")
	setTestOverlay(t, map[string]string{})
	runGoTests(t, caseDir, "TestLocalRejections", "TestLocal")
}

func TestCompiledSyncInput(t *testing.T) {
	pkg := loadTestPackage(t, caseDir)
	if _, err := compileFixedSetup(pkg.Func("timeUse")); err == nil || !strings.Contains(err.Error(), "sync_test.go:") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
	runGoTests(t, caseDir, "TestModelSyncInput")
	setTestOverlay(t, map[string]string{})
	runGoTests(t, caseDir, "TestSyncInput")
}

func TestCompiledCaseLabels(t *testing.T) {
	setTestOverlay(t, map[string]string{})
	runGoTests(t, caseDir, "TestCaseLabels")
}
