package modeltest

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

func lateInvariant(s *schedtest.Scenario) {
	alias := *s
	alias.Invariant(func() bool { return true })
}

func TestModelMisuse(t *testing.T) {
	for i := range 12 {
		m, err := schedtest.CompileCaseWithConfig(schedtest.ModelConfig{Mode: schedtest.ModelCompare}, i, func(s *schedtest.Scenario, i int) {
			data := []int{1, 2}
			if i == 6 {
				s.Invariant(func() bool { lateInvariant(s); return true })
			}
			if i == 7 {
				schedtest.Transition(s, func() int { lateInvariant(s); return 0 }, func(int, int) bool { return true })
			}
			s.Go("actor", func(a *schedtest.Actor) {
				a.Step("start")
				switch i {
				case 0:
					a.Choose("zero", 0)
				case 1:
					a.Choose("negative", -1)
				case 2:
					lateInvariant(s)
				case 3:
					s.Go("late", func(*schedtest.Actor) {})
				case 4:
					panic("invalid choice count")
				case 8:
					schedtest.Scratch(s, data)
				case 9:
					schedtest.Lanes(s, 0, data)
				case 10:
					schedtest.InferLanes(s, 0, 2)
				case 11:
					s.Can(func() bool { schedtest.Scratch(s, data); return true })
				case 5:
					s.Can(func() bool { lateInvariant(s); return true })
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		f, ok := errors.AsType[*schedtest.Failure](err)
		if !ok || f.Matches(f) != (i == 4) || errors.As(err, new(schedtest.Fault)) != (i == 4) || errors.As(err, new(schedtest.Limitation)) {
			t.Errorf("case %d: %v", i, err)
		}
	}
	m, err := schedtest.CompileLinear(schedtest.ModelConfig{}, 0, func(i, j int) (int, int) { return i, j }, func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
		s.Go("actor", func(*schedtest.Actor) { h.End(0, 0) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if f, ok := errors.AsType[*schedtest.Failure](err); !ok || f.Matches(f) {
		t.Errorf("invalid history: %v", err)
	}
}

func TestModelMisuseMutation(t *testing.T) {
	change := misuseMutation()
	result, err := change.Run(func(cfg schedtest.ModelConfig) (schedtest.Stats, error) {
		m, err := cfg.Compile(func(s *schedtest.Scenario) {
			s.Go("actor", func(a *schedtest.Actor) { a.Choose("mutant", 1) })
		})
		if err != nil {
			return schedtest.Stats{}, err
		}
		return m.Explore(schedtest.Options{})
	})
	if f, ok := errors.AsType[*schedtest.Failure](err); !ok || f.Matches(f) || result.Failure != nil {
		t.Fatalf("misuse counted as detection: %v, %v", result.Failure, err)
	}
}

func misuseMutation() schedtest.SourceMutation {
	return schedtest.SourceMutation{File: "api_misuse_test.go", Before: `a.Choose("mutant", ` + "1)", After: `a.Choose("mutant", 0)`}
}
