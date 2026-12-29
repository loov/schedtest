package schedtest

import (
	"strings"
	"testing"
)

func TestCompiledLocalCase(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	// Require the source diagnostics from fixed generation separately.
	// Run can use managed frames for both of these cases.
	setups := loadTestPackage(t, dir).Func("frameCases").AnonFuncs
	if len(setups) != 2 {
		t.Fatal("expected two frame cases")
	}
	for _, setup := range setups {
		if _, err := compileFixedSetup(setup); err == nil || !strings.Contains(err.Error(), "local_test.go:") {
			t.Errorf("%s: missing fixed layout diagnostic: %v", setup, err)
		}
	}
	runGoTests(t, dir, "TestModelLocal")
	setTestOverlay(t, map[string]string{})
	runGoTests(t, dir, "TestLocalRejections", "TestLocal")
}
