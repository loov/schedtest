package modeltest

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

type level uint8

// TestSprintf checks fmt.Sprintf, Sprint, Sprintln and Errorf with basic
// operands and modeled errors.
func TestSprintf(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		base := errors.New("base")
		s.Go("", func(a *schedtest.Actor) {
			n := a.Choose("n", 2)
			got := fmt.Sprintf("%d-%s-%v-%t-%q-%x-%5d|%%", n, "a", level(7), true, "q", 255, -3)
			if got != fmt.Sprint(n)+`-a-7-true-"q"-ff-   -3|%` {
				panic(got)
			}
			if got := fmt.Sprint("a", 1, 2, "b") + fmt.Sprintln("x", 3); got != "a1 2bx 3\n" {
				panic(got)
			}
			var none any
			if got := fmt.Sprintf("%v %v", base, none); got != "base <nil>" {
				panic(got)
			}
			err := fmt.Errorf("step %d: %w", n, base)
			if !errors.Is(err, base) || err.Error() != fmt.Sprintf("step %d: base", n) {
				panic(err.Error())
			}
			if plain := fmt.Errorf("plain %d", n); errors.Unwrap(plain) != nil || !strings.HasPrefix(plain.Error(), "plain ") {
				panic("plain")
			}
		})
	}, schedtest.Options{})
}

type named int

func (n named) String() string { return "named" }

// TestSprintfLimits checks that operands and verbs the model would print
// differently fail as limitations.
func TestSprintfLimits(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"Stringer": func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) { a.Step(fmt.Sprintf("%v", named(1))) })
		},
		"%T": func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) { a.Step(fmt.Sprintf("%T", 1)) })
		},
		"%w": func(s *schedtest.Scenario) {
			format := "%w"
			s.Go("", func(a *schedtest.Actor) { a.Step(fmt.Sprintf(format, errors.New("x"))) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := schedtest.Compile(setup)
			if err == nil {
				_, err = m.Explore(schedtest.Options{})
			}
			if !errors.As(err, new(schedtest.Limitation)) {
				t.Fatalf("want a limitation, got %v", err)
			}
		})
	}
}
