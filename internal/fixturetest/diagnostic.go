package fixturetest

import (
	"go/token"
	"path/filepath"
	"runtime"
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
	k := identify(setup, false)
	checkSource(t, k, k.pc)
}

func rejectAtSource(t *testing.T, shared bool, setups []Setup) {
	t.Helper()
	for _, setup := range setups {
		k := identify(setup, shared)
		checkSource(t, k, k.pc)
	}
}

// RejectInHelper expects a rejection in a different file from the setup.
func RejectInHelper(t *testing.T, setup Setup, helper any) {
	t.Helper()
	checkSource(t, identify(setup, false), identify(helper, false).pc)
}

func checkSource(t *testing.T, k key, pc uintptr) {
	t.Helper()
	file, _ := runtime.FuncForPC(pc).FileLine(pc)
	f := reject(t, k)
	if !sourceMatches(f.pos, file) {
		t.Errorf("%s (shared=%t): expected diagnostic in %s, got %v: %s", runtime.FuncForPC(k.pc).Name(), k.shared, file, f.pos, f.rejection)
	}
}

func sourceMatches(pos token.Position, file string) bool {
	if !pos.IsValid() || pos.Filename == "" || file == "" {
		return false
	}
	// A child built with -trimpath records the package import path.
	if filepath.IsAbs(pos.Filename) != filepath.IsAbs(file) {
		return filepath.Base(pos.Filename) == filepath.Base(file)
	}
	return filepath.Clean(pos.Filename) == filepath.Clean(file)
}
