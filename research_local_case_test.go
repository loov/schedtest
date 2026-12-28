package schedtest

import (
	"strings"
	"testing"
)

func TestStudyLocalCase(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	// Require the source diagnostics from fixed generation separately.
	// RunTest can use managed frames for both of these cases.
	setups := studyPackage(t, dir).Func("frameCases").AnonFuncs
	if len(setups) != 2 {
		t.Fatal("expected two frame cases")
	}
	for _, setup := range setups {
		if _, err := studyFixed(setup); err == nil || !strings.Contains(err.Error(), "local_test.go:") {
			t.Errorf("%s: missing fixed layout diagnostic: %v", setup, err)
		}
	}
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestModelLocal$", ".")
	guardBoundary(t, map[string]string{})
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestLocal(Rejections)?$", ".")
}
