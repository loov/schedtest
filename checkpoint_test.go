package schedtest

import (
	"errors"
	"maps"
	"sync"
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

// TestCheckpointBusySave checks that a checkpoint in use by a search cannot
// be saved or overwritten.
func TestCheckpointBusySave(t *testing.T) {
	data, err := (&Checkpoint{ID: "two"}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	busy := &Checkpoint{ID: "two"}
	busy.busy.Store(true)
	if _, err := busy.MarshalBinary(); err == nil {
		t.Error("saved a checkpoint in use")
	}
	if err := busy.UnmarshalBinary(data); err == nil {
		t.Error("restored into a checkpoint in use")
	}
	if !busy.busy.Load() {
		t.Error("released another search's checkpoint")
	}
}

// TestCheckpointStorageLimit checks that a search stopped by MaxBytes can
// resume from its checkpoint with a larger limit.
func TestCheckpointStorageLimit(t *testing.T) {
	m := twoWriters()
	var steps int64
	resume := m.Resume
	m.Resume = func(s [2]int, c Choice) [2]int { steps++; return resume(s, c) }
	m.StorageBytes = func() int64 { return steps }
	cp := &Checkpoint{ID: "storage"}
	if _, err := m.Explore(Options{Checkpoint: cp, MaxBytes: 2}); !errors.Is(err, ErrStorageLimit) {
		t.Fatal(err)
	}
	if st, err := m.Explore(Options{Checkpoint: cp, MaxBytes: 1 << 30}); err != nil || !st.Complete {
		t.Fatal(st, err)
	}
}

// TestCheckpointWideHits checks that coverage counts every variant of a
// choice too wide to spread under the one entry the ordering reads.
func TestCheckpointWideHits(t *testing.T) {
	m := Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s < 2 {
				return "wide", maxSpread + 1
			}
			return "", 0
		},
		Resume: func(s int, c Choice) int { return s + 1 },
	}
	cp := &Checkpoint{ID: "wide"}
	if st, err := m.Explore(Options{Checkpoint: cp, Coverage: true}); err != nil || !st.Complete {
		t.Fatal(st, err)
	}
	want := map[Choice]int{{Actor: 0, Label: "wide"}: 2 * (maxSpread + 1)}
	if !maps.Equal(cp.data.Hits, want) {
		t.Fatal(cp.data.Hits)
	}
}

// TestCheckpointStorageLimitCoverage checks that a goal reached before
// MaxBytes stopped the search still counts after resuming.
func TestCheckpointStorageLimitCoverage(t *testing.T) {
	m := twoWriters()
	m.goals = []goal[[2]int]{{"left first", func(s [2]int) bool { return s == [2]int{1, 0} }}}
	var steps int64
	resume := m.Resume
	m.Resume = func(s [2]int, c Choice) [2]int { steps++; return resume(s, c) }
	m.StorageBytes = func() int64 { return steps }
	cp := &Checkpoint{ID: "storage"}
	if _, err := m.Explore(Options{Checkpoint: cp, MaxBytes: 2}); !errors.Is(err, ErrStorageLimit) {
		t.Fatal(err)
	}
	if st, err := m.Explore(Options{Checkpoint: cp, MaxBytes: 1 << 30}); err != nil || !st.Complete {
		t.Fatal(st, err)
	}
}

// TestCheckpointDonePolling checks that another goroutine can poll Done
// while a search runs. Run it with -race.
func TestCheckpointDonePolling(t *testing.T) {
	cp := &Checkpoint{ID: "poll"}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				cp.Done()
			}
		}
	})
	_, err := twoWriters().Explore(Options{Checkpoint: cp})
	close(stop)
	wg.Wait()
	if err != nil || !cp.Done() {
		t.Fatal(err)
	}
}
