package fixturetest

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

// RejectAtSource requires the diagnostic to point into the setup file.
func RejectAtSource(t *testing.T, setups ...Setup) {
	t.Helper()
	rejectAtSource(t, false, setups)
}

// SharedRejectAtSource checks the same diagnostic with SharedMemory enabled.
func SharedRejectAtSource(t *testing.T, setups ...Setup) {
	t.Helper()
	rejectAtSource(t, true, setups)
}

// RejectCaseAtSource checks a named setup with a case input.
func RejectCaseAtSource[C any](t *testing.T, setup func(*st.Scenario, C)) {
	t.Helper()
	checkSource(t, identify(setup, false))
}

func rejectAtSource(t *testing.T, shared bool, setups []Setup) {
	t.Helper()
	for _, setup := range setups {
		checkSource(t, identify(setup, shared))
	}
}

func checkSource(t *testing.T, k key) {
	t.Helper()
	pc := k.pc
	fn := runtime.FuncForPC(pc)
	file, _ := fn.FileLine(pc)
	if reason := reject(t, k); !strings.Contains(reason, filepath.Base(file)+":") {
		t.Errorf("%s (shared=%t): expected source diagnostic, got %s", fn.Name(), k.shared, reason)
	}
}
