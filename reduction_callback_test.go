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
