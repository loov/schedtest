package schedtest

import (
	"bytes"
	"encoding/gob"
	"slices"
	"strings"
	"testing"
	"time"
)

// savedCheckpoint returns an unfinished search of m.
func savedCheckpoint(t *testing.T, m Machine[uint64]) []byte {
	t.Helper()
	cp := &Checkpoint{ID: "x"}
	if _, err := m.Explore(Options{Checkpoint: cp, MaxRuns: 5}); err != nil || cp.Done() {
		t.Fatal(cp.Done(), err)
	}
	data, err := cp.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestCheckpointCorrupt checks that a saved checkpoint is refused after any
// single flipped bit, at any shorter length and with bytes added to it. The
// changed data could otherwise resume to a complete result that skipped states.
func TestCheckpointCorrupt(t *testing.T) {
	m := Machine[uint64]{Actors: 6,
		Offer:  func(s uint64, i int) (string, int) { return "set", int(1 - s>>i&1) },
		Resume: func(s uint64, c Choice) uint64 { return s | 1<<c.Actor },
	}
	data := savedCheckpoint(t, m)
	restore := func(b []byte) error { return (&Checkpoint{ID: "x"}).UnmarshalBinary(b) }
	if err := restore(data); err != nil {
		t.Fatal(err)
	}
	accepted := 0
	for i := range data {
		if restore(data[:i]) == nil {
			t.Errorf("accepted %d of %d bytes", i, len(data))
		}
		for bit := range 8 {
			data[i] ^= 1 << bit
			if restore(data) == nil {
				accepted++
			}
			data[i] ^= 1 << bit
		}
	}
	if accepted > 0 {
		t.Errorf("accepted %d of %d flipped bits", accepted, 8*len(data))
	}
	if restore(append(slices.Clone(data), 0)) == nil {
		t.Error("accepted an extra byte")
	}

	// A refused checkpoint leaves the handle as it was.
	cp := &Checkpoint{ID: "x"}
	if err := cp.UnmarshalBinary(data); err != nil {
		t.Fatal(err)
	}
	if cp.UnmarshalBinary(data[1:]) == nil {
		t.Error("accepted a missing byte")
	}
	if st, err := m.Explore(Options{Checkpoint: cp}); err != nil || !st.Complete || st.States != 63 {
		t.Errorf("%+v, %v", st, err)
	}
}

// TestCheckpointOldVersion checks the message for a checkpoint from before
// checksums, used or not. Its bytes end without one, which is not corruption.
func TestCheckpointOldVersion(t *testing.T) {
	for _, d := range []frontier{
		{Version: 4, ID: "x", Seen: map[string]int{"a": 0}, Hits: map[Choice]int{{Label: "a"}: 1}},
		{ID: "x"},
	} {
		var buf bytes.Buffer
		if err := gob.NewEncoder(&buf).Encode(d); err != nil {
			t.Fatal(err)
		}
		err := (&Checkpoint{ID: "x"}).UnmarshalBinary(buf.Bytes())
		if err == nil || !strings.Contains(err.Error(), "incompatible checkpoint") {
			t.Errorf("version %d: %v", d.Version, err)
		}
	}
}

// TestCheckpointFrames checks that a checkpoint with a valid checksum still
// cannot name a choice outside its frames.
func TestCheckpointFrames(t *testing.T) {
	step := []branch{{Choice{Label: "a"}, 2}}
	for name, tt := range map[string]struct {
		frame cursor
		ok    bool
	}{
		"first":            {cursor{step, 0, 0}, true},
		"last variant":     {cursor{step, 0, 1}, true},
		"clock":            {cursor{[]branch{{Choice{Actor: -1, Delay: time.Second}, 1}}, 0, 0}, true},
		"no choices":       {cursor{nil, 0, 0}, false},
		"pick":             {cursor{step, 1, 0}, false},
		"negative pick":    {cursor{step, -1, 0}, false},
		"variant":          {cursor{step, 0, 2}, false},
		"negative variant": {cursor{step, 0, -1}, false},
		"count":            {cursor{[]branch{step[0], {Choice{Label: "b"}, 0}}, 0, 0}, false},
		"actor":            {cursor{[]branch{{Choice{Actor: -2}, 1}}, 0, 0}, false},
		"clock variant":    {cursor{[]branch{{Choice{Actor: -1, Delay: time.Second}, 2}}, 0, 0}, false},
		"clock delay":      {cursor{[]branch{{Choice{Actor: -1}, 1}}, 0, 0}, false},
		"actor delay":      {cursor{[]branch{{Choice{Delay: time.Second}, 1}}, 0, 0}, false},
		"choice variant":   {cursor{[]branch{{Choice{Variant: -1}, 1}}, 0, 0}, false},
	} {
		saved := &Checkpoint{ID: "x", data: frontier{Version: checkpointVersion, ID: "x", Seen: map[string]int{"a": 0}, Hits: map[Choice]int{{Label: "a"}: 1}, Frames: []cursor{{step, 0, 0}, tt.frame}}}
		data, err := saved.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		if err := (&Checkpoint{ID: "x"}).UnmarshalBinary(data); (err == nil) != tt.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
