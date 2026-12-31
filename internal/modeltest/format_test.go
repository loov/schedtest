package modeltest

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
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
			if got := fmt.Sprintf("%*.*s", index(3), index(1), "ab"); got != "  a" {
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

type index int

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
		"custom error with %d": func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) { a.Step(fmt.Sprintf("%d", codeError{1})) })
		},
		"custom error in Sprint": func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) { a.Step(fmt.Sprint(codeError{1}, 2)) })
		},
		"%w": func(s *schedtest.Scenario) {
			format := "%w"
			s.Go("", func(a *schedtest.Actor) { a.Step(fmt.Sprintf(format, errors.New("x"))) })
		},
		"%w must not call Error": func(s *schedtest.Scenario) {
			format := "%w"
			s.Go("", func(a *schedtest.Actor) {
				a.Step(fmt.Sprintf(format, exitingError{}))
				panic("continued")
			})
		},
		"star after width": func(s *schedtest.Scenario) {
			format := "%1*"
			s.Go("", func(a *schedtest.Actor) {
				a.Step(fmt.Sprintf(format, index(1)))
			})
		},
		"star after dynamic width": func(s *schedtest.Scenario) {
			format := "%**v"
			s.Go("", func(a *schedtest.Actor) {
				a.Step(fmt.Errorf(format, index(1), index(2)).Error())
			})
		},
		"named type with a padded wrong verb": func(s *schedtest.Scenario) {
			format := "%5s"
			s.Go("", func(a *schedtest.Actor) { a.Step(fmt.Sprintf(format, index(1))) })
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

// TestFormatCustomError checks that fmt.Errorf, Sprintf and Sprintln
// print a custom error by its Error method and that Errorf still wraps it.
func TestFormatCustomError(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			cause := &wrappedError{errors.New("inner")}
			err := fmt.Errorf("op %d: %w", 3, cause)
			if err.Error() != "op 3: wrapped" || !errors.Is(err, cause) || errors.Unwrap(err) != cause {
				panic("Errorf")
			}
			if got := fmt.Sprintf("%v|%s|%q|%x", codeError{1}, cause, codeError{2}, codeError{3}); got != `code|wrapped|"code"|636f6465` {
				panic(got)
			}
			if got := fmt.Sprintln(codeError{1}, 2); got != "code 2\n" {
				panic(got)
			}
			if fmt.Errorf("again: %w", err).Error() != "again: op 3: wrapped" {
				panic("nested")
			}
		})
	}, schedtest.Options{})
}

type exitingError struct{}

func (exitingError) Error() string { runtime.Goexit(); return "" }
func TestErrorGoexit(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var done bool
		s.Go("", func(a *schedtest.Actor) {
			defer func() { done = true }()
			_ = fmt.Sprintf("%v", exitingError{})
			panic("continued after Goexit")
		})
		s.Eventually(func() bool { return done })
	}, schedtest.Options{})
}

type editJoin struct{ children []error }

func (e editJoin) Error() string {
	e.children[0] = errors.New("new")
	return "edit"
}

func TestFormatOperandOrder(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("print", func(*schedtest.Actor) {
			old := errors.New("old")
			j := errors.Join(old)
			edit := editJoin{j.(interface{ Unwrap() []error }).Unwrap()}
			if got := fmt.Sprintf("%s/%v/%q", j, edit, j); got != "old/edit/\"new\"" {
				panic(got)
			}
			edit.children[0] = old
			if got := fmt.Sprintln(j, edit, j); got != "old edit new\n" {
				panic(got)
			}
			edit.children[0] = old
			err := fmt.Errorf("%w/%v/%v", j, edit, j)
			if err.Error() != "old/edit/new" || errors.Unwrap(err) != j {
				panic(err)
			}
		})
	})
}

type formatNumber[T any] int
type formatAlias = formatNumber[int]

func diagnostic[T ~int](n T, format string) string {
	args := []any{n, n, n, true, nil}
	return fmt.Sprintf(format, args...)
}

func TestFormatNames(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("format", func(*schedtest.Actor) {
			for _, n := range []formatAlias{1, 2} {
				got := diagnostic(n, "%s %d")
				num := fmt.Sprint(int(n))
				if got != "%!s(modeltest.formatNumber[int]="+num+") "+num+"%!(EXTRA modeltest.formatNumber[int]="+num+", bool=true, <nil>)" {
					panic(got)
				}
			}
			format := "%d %% %w"
			base := errors.New("base")
			err := fmt.Errorf(format, levelName("test"), base, onOff(false))
			if !errors.Is(err, base) || err.Error() != "%!d(modeltest.levelName=test) % base%!(EXTRA modeltest.onOff=false)" {
				panic(err.Error())
			}
		})
	}
	if _, err := native.Explore(t, setup, schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare, schedtest.ModelReference} {
		m, err := (schedtest.ModelConfig{Mode: mode}).Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		m.Search(t, schedtest.Options{})
	}
}

// A constant format can use the Go type directly. General formatting
// reconstructs named scalars only for plain verb mismatch diagnostics.
func TestSprintfNamedTypes(t *testing.T) {
	typeName := func(s *schedtest.Scenario) {
		s.Go("type", func(a *schedtest.Actor) {
			if got := fmt.Sprintf("%T", level(7)); got != "modeltest.level" {
				a.Fatal(got)
			}
		})
	}
	mismatch := func(s *schedtest.Scenario) {
		s.Go("mismatch", func(a *schedtest.Actor) {
			if got := fmt.Sprintf([]string{"%s"}[0], level(7)); got != "%!s(modeltest.level=7)" {
				a.Fatal(got)
			}
		})
	}
	explore := func(cfg schedtest.ModelConfig, setup func(*schedtest.Scenario)) error {
		m, err := cfg.Compile(setup)
		if err == nil {
			_, err = m.Explore(schedtest.Options{})
		}
		return err
	}
	managed := schedtest.ModelConfig{MaxInstructions: 10000}
	if err := explore(schedtest.ModelConfig{}, typeName); err != nil {
		t.Error(err)
	}
	if err := explore(managed, typeName); !errors.As(err, new(schedtest.Limitation)) {
		t.Errorf("want a limitation, got %v", err)
	}
	for _, cfg := range []schedtest.ModelConfig{{}, managed} {
		if err := explore(cfg, mismatch); err != nil {
			t.Error(err)
		}
	}
}
