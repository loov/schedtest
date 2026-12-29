package schedtest

import (
	_ "embed"
	"fmt"
	"strings"
	"testing"
)

//go:embed internal/modeltest/_checks/case_channel.go
var probeCaseChannel []byte

//go:embed internal/compilertest/caseinput/_checks/input.go
var probeInput []byte

//go:embed internal/compilertest/caseinput/_checks/queue_history.go
var probeQueueHistory []byte

func TestFixedCase(t *testing.T) {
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
			compareFixedFixture(t, caseDir, probeInput, code, pkg(t).Func(name))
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
	pkg := fixturePackage(caseDir)
	for _, name := range []string{"Pipe", "Drain"} {
		t.Run(name, func(t *testing.T) {
			code, err := compileFixedSetup(pkg(t).Func(name))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar setupSSA = %s\nvar expectedSSA = expected%s\nvar casesSSA = pipes\n", name, name)
			compareFixedFixture(t, caseDir, probeInput, code, pkg(t).Func(name))
		})
	}
	t.Run("QueueHistory", func(t *testing.T) {
		code, err := compileFixedSetup(pkg(t).Func("QueueHistory"))
		if err != nil {
			t.Fatal(err)
		}
		compareFixedFixture(t, caseDir, probeQueueHistory, code, pkg(t).Func("QueueHistory"))
	})
	t.Run("History", func(t *testing.T) {
		fn := fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestChannelWaitHistory"), "")
		code, err := compileFixedSetup(fn)
		if err != nil {
			t.Fatal(err)
		}
		checkFixedFixture(t, modelDir, probeCaseChannel, code)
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
}

func TestCompiledSyncInput(t *testing.T) {
	pkg := loadTestPackage(t, caseDir)
	if _, err := compileFixedSetup(pkg.Func("timeUse")); err == nil || !strings.Contains(err.Error(), "sync_test.go:") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
}
