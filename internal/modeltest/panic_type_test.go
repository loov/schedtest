package modeltest

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

func localCode[T any]() any {
	type code int
	return code(1)
}

func selectedPanic(i int) any {
	type number = int
	switch i {
	case 0:
		return 1
	case 1:
		return number(1)
	case 2:
		return "1"
	case 3:
		type code int
		return code(1)
	case 4:
		return func() any { type code int; return code(1) }()
	case 5:
		return localCode[int]()
	default:
		return localCode[string]()
	}
}

// The same panic site and message need not mean the same failure.
func TestMatchInterpretedPanic(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
		var failures []*schedtest.Failure
		for i := range 7 {
			m, err := schedtest.CompileCaseWithConfig(schedtest.ModelConfig{Mode: mode}, i, func(s *schedtest.Scenario, i int) {
				s.Go("boom", func(*schedtest.Actor) { panic(selectedPanic(i)) })
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{})
			f, ok := errors.AsType[*schedtest.Failure](err)
			if !ok {
				t.Fatal(err)
			}
			if _, ok := errors.AsType[schedtest.Fault](err); !ok {
				t.Fatal(err)
			}
			failures = append(failures, f)
			for j, prior := range failures {
				if f.Matches(prior) != (i == j || i == 1 && j == 0) {
					t.Errorf("mode %d: match for %d and %d: %s vs %s", mode, i, j, f.Cause, prior.Cause)
				}
			}
		}
	}
}
