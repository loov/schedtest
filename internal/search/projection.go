package search

import (
	"fmt"
	"testing"
)

// NativeReplay describes one replay with the real Go implementation.
// Reproduced means the native failure matches the modeled one. A mismatch
// can also mean Go ran operations in a different order between steps.
type NativeReplay struct {
	Reference    error
	Schedule     string
	Replacements []string
	Native       error
	Reproduced   bool
}

// ReplayNative checks failure on the original compiled machine, then
// runs the real Go scenario in the recorded order of actor entries,
// Step and Choose calls. Keep the initial state and callbacks unchanged.
// Use only when external calls are safe to repeat and the actors can
// stop at explicit steps.
func (m Machine[Snapshot]) ReplayNative(t *testing.T, failure error) (NativeReplay, error) {
	t.Helper()
	f, ok := SearchFailure(failure)
	if !ok || m.bind.Native == nil {
		return NativeReplay{}, fmt.Errorf("schedtest: expected a failure from a compiled model")
	}
	if !m.unmodifiedCompiledMachine() {
		return NativeReplay{}, fmt.Errorf("schedtest: native projection requires an unmodified compiled machine")
	}
	if err := CheckPanicNil(); err != nil {
		return NativeReplay{}, err
	}
	return m.bind.Native(t, f)
}

// replayFunc reruns a model failure against the original Go code.
type ReplayFunc func(*testing.T, *Failure) (NativeReplay, error)
