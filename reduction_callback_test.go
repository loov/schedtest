package schedtest

import (
	"errors"
	"testing"
	"time"
)

func TestReductionPanic(t *testing.T) {
	change := SourceMutation{"source_mutation_test.go", "want !=" + " 41", "want != 42"}
	for _, name := range []string{"access", "clock", "partial", "parallel", "canonical", "representative", "coverage order", "coverage hit", "check"} {
		t.Run(name, func(t *testing.T) {
			m := twoWriters()
			o := Options{Reduction: ReductionDPOR}
			m.Access = func([2]int, int) Access { return Access{Unknown: true} }
			m.Canonical = func(s [2]int) [2]int { return s }
			switch name {
			case "access", "partial", "parallel":
				m.Access = func([2]int, int) Access { panic("bad footprint") }
				if name != "access" {
					o.Reduction = ReductionPartialOrder
				}
				if name == "parallel" {
					o.Workers = 2
				}
			case "clock":
				m.Delay = func([2]int) time.Duration { return 0 }
				m.ClockAccess = func([2]int) Access { panic("bad clock") }
			case "canonical":
				o.Symmetry = true
				m.Canonical = func([2]int) [2]int { panic("bad key") }
			case "representative":
				o = Options{Symmetry: true}
				m.Representative = func([2]int, int) bool { panic("bad representative") }
			case "coverage order", "coverage hit":
				o = Options{Coverage: true}
				if name == "coverage hit" {
					m.Actors = 1 // a single offer skips ordering
				}
				m.Site = func([2]int, int) string { panic("bad site") }
			case "check":
				m.Check = func([2]int) error { panic("scenario") }
			}
			r, err := change.Run(func(ModelConfig) (Stats, error) { return m.Explore(o) })
			if name == "check" {
				if err != nil || r.Failure == nil || r.Failure.Reproducer() == nil {
					t.Fatalf("missing scenario failure %v", err)
				}
				return
			}
			f, ok := errors.AsType[*Failure](err)
			if !ok || r.Failure != nil {
				t.Fatalf("reduction counted as detection: %v", err)
			}
			if _, err := f.ReplayOptions(); err == nil || f.Matches(f) || f.Reproducer() != nil {
				t.Fatal("exported reduction panic")
			}
		})
	}
}

// A panic while measuring storage belongs to the search, even if the
// value that panics would normally count as a detected mutation.
func TestStoragePanic(t *testing.T) {
	change := SourceMutation{"source_mutation_test.go", "want !=" + " 41", "want != 42"}
	for _, when := range []string{"initial", "step", "final", "coverage", "report", "symmetry"} {
		t.Run(when, func(t *testing.T) {
			steps := 0
			fail := when == "initial" || when == "report"
			m := Machine[int]{
				Actors: 1,
				Offer:  func(s, _ int) (string, int) { return "go", min(1, 2-s) },
				Resume: func(s int, _ Choice) int {
					steps++
					if when == "step" || steps > 2 { // reduction or sampling after the two-step path
						fail = true
					}
					return s + 1
				},
				Terminal: func(s int) error { fail = fail || when == "final"; return nil },
				StorageBytes: func() int64 {
					if fail {
						panic(Violation("storage"))
					}
					return 1
				},
			}
			o := Options{MaxBytes: 10}
			switch when {
			case "coverage":
				m.goals = []goal[int]{{"two", func(s int) bool { return s == 2 }}}
				o.OnCover = func(Witness) { t.Error("published witness after accounting failed") }
			case "report":
				o = Options{Storage: func(StorageStats) { t.Error("reported invalid storage") }}
			case "symmetry":
				o.Symmetry = true
				m.Canonical = func(s int) int { return s }
			}
			result, err := change.Run(func(ModelConfig) (Stats, error) { return m.Explore(o) })
			if err == nil || result.Failure != nil || result.Stats.Complete {
				t.Fatalf("got %+v, %v, %d steps", result, err, steps)
			}
		})
	}
}

func TestCheckpointStoragePanic(t *testing.T) {
	for _, at := range []string{"initial", "step", "report"} {
		t.Run(at, func(t *testing.T) {
			var stepped bool
			m := Machine[int]{Actors: 1, Offer: func(s, _ int) (string, int) { return "go", 1 - s }, Resume: func(int, Choice) int { stepped = true; return 1 },
				StorageBytes: func() int64 {
					if stepped || at == "initial" {
						panic("account")
					}
					return 1
				}}
			cp := &Checkpoint{ID: "storage"}
			o := Options{Checkpoint: cp, MaxBytes: 10}
			if at == "report" {
				o.MaxBytes = 0
				o.Storage = func(StorageStats) { t.Fatal("reported invalid storage") }
			}
			if st, err := m.Explore(o); err == nil || st.Complete || cp.Done() {
				t.Errorf("complete %v, done %v, err %v", st.Complete, cp.Done(), err)
			}
			if _, err := cp.MarshalBinary(); err == nil {
				t.Error("saved failed checkpoint")
			}
			if _, err := m.Explore(Options{Checkpoint: cp}); err == nil {
				t.Error("resumed failed checkpoint")
			}
		})
	}
}
