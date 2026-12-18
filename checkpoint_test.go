package schedtest

import (
	"errors"
	"testing"
)

// TestCheckpointMisuse checks that a checkpoint the search cannot use is a
// plain error, not a model failure with replay advice.
func TestCheckpointMisuse(t *testing.T) {
	m := twoWriters()
	used := &Checkpoint{ID: "two"}
	if _, err := m.Explore(Options{Checkpoint: used, MaxRuns: 1}); err != nil {
		t.Fatal(err)
	}
	failing := twoWriters()
	failing.Terminal = func([2]int) error { return Deadlock(0) }
	failed := &Checkpoint{ID: "two"}
	if _, err := failing.Explore(Options{Checkpoint: failed}); err == nil {
		t.Fatal("deadlock not reported")
	}
	busy := &Checkpoint{ID: "two"}
	busy.busy.Store(true)
	for _, tt := range []struct {
		name string
		opts Options
	}{
		{"missing ID", Options{Checkpoint: &Checkpoint{}}},
		{"changed configuration", Options{Checkpoint: used, MaxSteps: 7}},
		{"failed", Options{Checkpoint: failed}},
		{"in use", Options{Checkpoint: busy}},
	} {
		_, err := m.Explore(tt.opts)
		var f *Failure
		if err == nil || errors.As(err, &f) {
			t.Errorf("%s: got %v, want a plain error", tt.name, err)
		}
	}
	if !busy.busy.Load() {
		t.Fatal("rejected search released another search's checkpoint")
	}
	if used.busy.Load() {
		t.Fatal("search did not release its checkpoint")
	}
}

// TestUnusedCheckpoint checks that a checkpoint saved before its first search
// can be restored and used.
func TestUnusedCheckpoint(t *testing.T) {
	data, err := (&Checkpoint{ID: "two"}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	cp := &Checkpoint{ID: "two"}
	if err := cp.UnmarshalBinary(data); err != nil {
		t.Fatal(err)
	}
	if st, err := twoWriters().Explore(Options{Checkpoint: cp}); err != nil || !st.Complete || !cp.Done() {
		t.Fatal(st, err)
	}
}
