package schedtest

import (
	"strings"
	"testing"
)

func TestCompiledSyncInput(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	pkg := loadTestPackage(t, dir)
	if _, err := compileFixedSetup(pkg.Func("timeUse")); err == nil || !strings.Contains(err.Error(), "sync_test.go:") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
	runGoTests(t, dir, "TestModelSyncInput")
	setTestOverlay(t, map[string]string{})
	runGoTests(t, dir, "TestSyncInput")
}

func TestCompiledCaseLabels(t *testing.T) {
	setTestOverlay(t, map[string]string{})
	runGoTests(t, "internal/ssac/testdata/caseinput", "TestCaseLabels")
}
