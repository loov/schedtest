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
	for _, setup := range setups {
		pc := identify(setup, false).pc
		fn := runtime.FuncForPC(pc)
		file, _ := fn.FileLine(pc)
		if reason := Reject(t, setup); !strings.Contains(reason, filepath.Base(file)+":") {
			t.Errorf("%s: expected source diagnostic, got %s", fn.Name(), reason)
		}
	}
}
