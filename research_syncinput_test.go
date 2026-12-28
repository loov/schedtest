package schedtest

import (
	"strings"
	"testing"
)

func TestStudySyncInput(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	pkg := studyPackage(t, dir)
	if _, err := studyFixed(pkg.Func("timeUse")); err == nil || !strings.Contains(err.Error(), "sync_test.go:") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestModelSyncInput$", ".")
	guardBoundary(t, map[string]string{})
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestSyncInput$", ".")
}

func TestStudyCaseLabels(t *testing.T) {
	guardBoundary(t, map[string]string{})
	studyRun(t, "internal/ssac/testdata/caseinput", "go", "test", "-count=1", "-run", "^TestCaseLabels$", ".")
}
