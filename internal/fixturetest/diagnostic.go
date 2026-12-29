package fixturetest

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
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

func rejectAtSource(t *testing.T, shared bool, setups []Setup) {
	t.Helper()
	for _, setup := range setups {
		pc := identify(setup, shared).pc
		fn := runtime.FuncForPC(pc)
		file, _ := fn.FileLine(pc)
		if reason := reject(t, setup, shared); !strings.Contains(reason, filepath.Base(file)+":") {
			t.Errorf("%s (shared=%t): expected source diagnostic, got %s", fn.Name(), shared, reason)
		}
	}
}
