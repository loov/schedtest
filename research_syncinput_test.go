package schedtest

import (
	"strings"
	"testing"
)

func TestStudySyncInput(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	pkg := studyPackage(t, dir)
	for _, name := range []string{"timeUse", "setOnce"} {
		if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "sync_test.go:") {
			t.Fatalf("missing source diagnostic for %s: %v", name, err)
		}
	}
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestModelSyncInput$", ".")
	guardBoundary(t, map[string]string{})
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestSyncInput$", ".")
}
