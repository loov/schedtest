package modeltest

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestModelFormatWidth(t *testing.T) {
	for _, setup := range []func(*schedtest.Scenario){
		func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				args := make([]any, 68)
				for i := range args {
					args[i] = "x"
				}
				a.Step(fmt.Sprintf(strings.Repeat("%1000000s", 68), args...))
			})
		},
		func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				a.Fatalf(strings.Repeat("%[1]*[2]d", 68), 1000000, 1)
			})
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if err == nil || !strings.Contains(err.Error(), "fmt field width exceeds model allocation limit") {
			t.Fatalf("expected fmt field limit, got %v", err)
		}
	}
}

// A second width specifier is an invalid verb. It consumes an argument
// of its own but the letter after it is ordinary text.
func TestFormatWrapPosition(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("format", func(*schedtest.Actor) {
			cause := errors.New("cause")
			check := func(format string, args ...any) {
				if errors.Unwrap(fmt.Errorf(format+" %w", append(args, cause)...)) != cause {
					panic(format)
				}
			}
			check("%**v", 1, 2)
			check("%.*+v", 1, 2)
			check("%1*d", 1)
			check("%*.*s %%", 3, 1, "abc")
			check("%-0*d", 2, 3)
			check("%*%", 2)
		})
	}
	schedtest.Test(t, setup, schedtest.Options{})
	schedtest.Check(t, setup, schedtest.Options{})
}
