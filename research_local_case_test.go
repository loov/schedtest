package schedtest

import (
	"strings"
	"testing"
)

func TestStudyLocalCase(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	// Require the source diagnostics from fixed generation separately.
	// RunTest can use managed frames for both of these cases.
	setups := loadTestPackage(t, dir).Func("frameCases").AnonFuncs
	if len(setups) != 2 {
		t.Fatal("expected two frame cases")
	}
	for _, setup := range setups {
		if _, err := compileFixedSetup(setup); err == nil || !strings.Contains(err.Error(), "local_test.go:") {
			t.Errorf("%s: missing fixed layout diagnostic: %v", setup, err)
		}
	}
	runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestModelLocal$", ".")
	setTestOverlay(t, map[string]string{})
	runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestLocal(Rejections)?$", ".")
}
