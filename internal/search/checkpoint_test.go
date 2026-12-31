package search

import (
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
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

// TestCheckpointStorageLimitHits checks that a step stopped by MaxBytes
// counts once, so a coverage search resumes in its usual order.
func TestCheckpointStorageLimitHits(t *testing.T) {
	run := func(limits ...int64) map[Choice]int {
		m := twoWriters()
		var steps int64
		resume := m.Resume
		m.Resume = func(s [2]int, c Choice) [2]int { steps++; return resume(s, c) }
		m.StorageBytes = func() int64 { return steps }
		cp := &Checkpoint{ID: "hits"}
		for _, limit := range limits {
			if _, err := m.Explore(Options{Checkpoint: cp, Coverage: true, MaxBytes: limit}); err != nil && !errors.Is(err, ErrStorageLimit) {
				t.Fatal(err)
			}
		}
		return cp.Data.Hits
	}
	if got, want := run(1, 3, 5, 100), run(100); !maps.Equal(got, want) {
		t.Errorf("hits %v, want %v", got, want)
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
	if !maps.Equal(cp.Data.Hits, want) {
		t.Fatal(cp.Data.Hits)
	}
}

// TestCheckpointStorageLimitCoverage checks that a goal reached before
// MaxBytes stopped the search still counts after resuming.
func TestCheckpointStorageLimitCoverage(t *testing.T) {
	m := twoWriters()
	m.bind.Goals = []Goal[[2]int]{{"left first", func(s [2]int) bool { return s == [2]int{1, 0} }}}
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

// TestCheckpointVersion pins the order in which a seeded search tries
// choices. A resumed search has to continue in the order that the saved one
// started with, so increase checkpointVersion whenever this order or the
// contents of frontier change, then update the version and paths here.
func TestCheckpointVersion(t *testing.T) {
	// Each actor picks one of two variants, and the clock advances once.
	m := Machine[[3]int]{Actors: 2,
		Offer: func(s [3]int, i int) (string, int) {
			if s[i] == 0 {
				return "pick", 2
			}
			return "", 0
		},
		Resume: func(s [3]int, c Choice) [3]int {
			if c.Actor < 0 {
				s[2] = 1
			} else {
				s[c.Actor] = c.Variant + 1
			}
			return s
		},
		Delay: func(s [3]int) time.Duration { return time.Duration(1 - s[2]) },
	}
	var cp *Checkpoint
	for _, coverage := range []bool{false, true} {
		var paths []string
		cp = &Checkpoint{ID: "order"}
		o := Options{Checkpoint: cp, Seed: 7, Coverage: coverage, Exhaustive: true, MaxRuns: 10,
			Trace: func(p []Choice) { paths = append(paths, Schedule(p)) }}
		if _, err := m.Explore(o); err != nil {
			t.Fatal(err)
		}
		want := []string{"1,@1ns,0", "1,@1ns,0.1", "1,0.1,@1ns", "1,0,@1ns", "@1ns,1.1,0", "@1ns,1.1,0.1"}
		if coverage {
			want = append(want, "@1ns,1,0.1", "@1ns,1,0", "@1ns,0,1.1", "@1ns,0,1")
		} else {
			want = append(want, "@1ns,0,1", "@1ns,0,1.1", "@1ns,1,0.1", "@1ns,1,0")
		}
		if checkpointVersion != 5 || !slices.Equal(paths, want) {
			t.Errorf("version %d, coverage %v, order %q", checkpointVersion, coverage, paths)
		}
	}

	restore := func() error {
		data, err := cp.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		return (&Checkpoint{ID: cp.ID}).UnmarshalBinary(data)
	}
	if err := restore(); err != nil {
		t.Error(err)
	}
	cp.Data.Version--
	if restore() == nil {
		t.Error("restored a checkpoint with the order of an older version")
	}
}

// A callback can return the storage error after its state has entered Seen.
func TestCheckpointCallbackLimit(t *testing.T) {
	for _, limit := range []int64{0, 100} {
		for _, failure := range []error{ErrStorageLimit, errors.Join(ErrStorageLimit, Violation("bad"))} {
			m := twoWriters()
			m.StorageBytes = func() int64 { return 1 }
			m.Terminal = func([2]int) error { return failure }
			cp := &Checkpoint{ID: "two"}
			opts := Options{Checkpoint: cp, MaxBytes: limit}
			if _, err := m.Explore(opts); !errors.Is(err, ErrStorageLimit) {
				t.Fatal(err)
			}
			if _, err := cp.MarshalBinary(); err == nil {
				t.Error("saved a failed checkpoint")
			}
			if st, err := m.Explore(opts); err == nil || st.Complete {
				t.Error("resumed past the failure", st, err)
			}
		}
	}
}
func TestUnusedCheckpointID(t *testing.T) {
	if _, err := new(Checkpoint).MarshalBinary(); err == nil {
		t.Error("saved checkpoint without an ID")
	}
	data, err := (&Checkpoint{ID: "a"}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	for _, maxRuns := range []int{0, 1} {
		cp := &Checkpoint{ID: "b"}
		st := twoWriters().Search(t, Options{Checkpoint: cp, MaxRuns: maxRuns})
		if err := cp.UnmarshalBinary(data); err == nil || cp.Done() != st.Complete || len(cp.Data.Seen) != st.States {
			t.Errorf("runs %d: restore %v, done %t, states %d", maxRuns, err, cp.Done(), len(cp.Data.Seen))
		}
	}
}
func TestCheckpointTerminalStorage(t *testing.T) {
	var used int64
	m := Machine[int]{Actors: 1, Offer: func(s int, _ int) (string, int) { return "run", 1 - s }, Resume: func(s int, c Choice) int { return s + 1 },
		Terminal: func(int) error { used = 2; return nil }, StorageBytes: func() int64 { return used }}
	m.bind.Goals = []Goal[int]{{"never", func(int) bool { return false }}}
	cp := &Checkpoint{ID: "terminal"}
	st, err := m.Explore(Options{Checkpoint: cp, MaxBytes: 1})
	if !errors.Is(err, ErrStorageLimit) || st.Complete || cp.Done() {
		t.Errorf("%+v done %v: %v", st, cp.Done(), err)
	}
	data, err := cp.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	saved := &Checkpoint{ID: cp.ID}
	if err = saved.UnmarshalBinary(data); err != nil || saved.Done() {
		t.Fatalf("restored done %v: %v", saved.Done(), err)
	}
	again, err := m.Explore(Options{Checkpoint: saved, MaxBytes: 1})
	if !errors.Is(err, ErrStorageLimit) || again.States == 0 || again.States != st.States || again.Steps != 0 || again.Runs != 0 {
		t.Fatalf("resume %+v after %+v: %v", again, st, err)
	}
	st, err = m.Explore(Options{Checkpoint: saved, MaxBytes: 2})
	if err == nil || st.Steps != 0 || st.Runs != 0 || saved.Done() {
		t.Fatalf("%+v done %v: %v", st, saved.Done(), err)
	}
}
func TestCheckpointAttachCallbacks(t *testing.T) {
	m := twoWriters()
	m.StorageBytes = func() int64 { return 1 }
	m.bind.Goals = []Goal[[2]int]{{"initial", func([2]int) bool { return true }}}
	cp := &Checkpoint{ID: "callbacks"}
	if _, err := m.Explore(Options{Checkpoint: cp, MaxRuns: 1}); err != nil || cp.Done() {
		t.Fatal(cp.Done(), err)
	}
	var traces, storage, goals int
	st, err := m.Explore(Options{Checkpoint: cp, ExpectedStates: 10, Trace: func([]Choice) { traces++ }, Storage: func(StorageStats) { storage++ }, OnCover: func(Witness) { goals++ }})
	if err != nil || !st.Complete || traces == 0 || storage != 1 || goals != 1 {
		t.Fatal(st, err, traces, storage, goals)
	}
}

// A checkpoint replays the prefix leading to its next branch. That
// replay must respect fresh limits without charging the saved steps.
func TestCheckpointPrefixLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		m := Machine[int]{
			Actors: 1,
			Offer: func(s, _ int) (string, int) {
				if s < 10 {
					return "step", 1
				}
				if s == 10 {
					return "last", 2
				}
				return "", 0
			},
			StorageBytes: func() int64 { return int64(calls) },
			Resume:       func(s int, _ Choice) int { calls++; time.Sleep(time.Second); return s + 1 },
		}
		cp := &Checkpoint{ID: "reconstruct"}
		o := Options{MaxRuns: 1, Coverage: true, Checkpoint: cp}
		if st, err := m.Explore(o); err != nil || st.Steps != 11 || cp.Done() {
			t.Fatal(st, err)
		}
		hits := maps.Clone(cp.Data.Hits)
		calls = 0
		o.TimeLimit = 3 * time.Second
		st, err := m.Explore(o)
		if err != nil || st.Steps != 0 || st.Runs != 0 || cp.Done() || calls != 3 || !maps.Equal(cp.Data.Hits, hits) {
			t.Fatalf("%+v, %v, %d calls, hits %v", st, err, calls, cp.Data.Hits)
		}
		calls = 0
		o.TimeLimit, o.MaxBytes = 0, 3
		st, err = m.Explore(o)
		if !errors.Is(err, ErrStorageLimit) || st.Steps != 0 || st.Runs != 0 || cp.Done() || calls != 4 || !maps.Equal(cp.Data.Hits, hits) {
			t.Fatalf("%+v, %v, %d calls, hits %v", st, err, calls, cp.Data.Hits)
		}
		o.MaxBytes = 100
		if st, err := m.Explore(o); err != nil || st.Steps != 1 || !st.Complete || !cp.Done() {
			t.Fatal(st, err)
		}
	})
}
func TestPolicyFailedStep(t *testing.T) {
	m := twoWriters()
	m.Resume = func([2]int, Choice) [2]int { panic("first transition") }
	for _, opts := range []Options{{}, {Seed: 1}, {Coverage: true}, {PreemptionBound: new(0)}, {Checkpoint: &Checkpoint{ID: "first"}}} {
		st, err := m.Explore(opts)
		if !Has[*PanicFailure](err) || st.Steps != 1 {
			t.Errorf("%+v: %d steps, error %v", opts, st.Steps, err != nil)
		}
	}
}
func TestDeadlineAtPathLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, opts := range []Options{{}, {Seed: 1}, {Coverage: true}, {Checkpoint: &Checkpoint{ID: "timed"}}} {
			opts.MaxSteps = 1
			opts.TimeLimit = time.Second
			m := twoWriters()
			resume := m.Resume
			m.Resume = func(s [2]int, c Choice) [2]int { time.Sleep(time.Second); return resume(s, c) }
			st, err := m.Explore(opts)
			if err != nil || st.Complete || st.Steps != 1 {
				t.Errorf("steps %d complete %t: %v", st.Steps, st.Complete, err)
			}
			if cp := opts.Checkpoint; cp != nil {
				if _, err := cp.MarshalBinary(); err != nil {
					t.Error(err)
				}
			}
		}
	})
}
