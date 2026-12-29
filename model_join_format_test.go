package schedtest

import (
	"errors"
	"fmt"
	"testing"
)

type formattedError int

func (formattedError) Error() string { return "custom" }

type fieldError struct{ called *bool }

func (e fieldError) Error() string { *e.called = true; return "field" }

func TestJoinedFormatOperands(t *testing.T) {
	setup := func(s *Scenario) {
		s.Go("format", func(a *Actor) {
			called := false
			f := "%v"
			joined := errors.Join(errors.New("x"))
			const extra = "custom%!(EXTRA *errors.joinError=x)"
			switch a.Choose("operation", 6) {
			case 0:
				if got := fmt.Sprintf(f, formattedError(1), joined); got != extra {
					a.Fatal(got)
				}
			case 1:
				if got := fmt.Errorf(f, formattedError(1), joined).Error(); got != extra {
					a.Fatal(got)
				}
			case 2:
				f = "%v %*s"
				if got := fmt.Sprintf(f, formattedError(1), errors.Join(fieldError{&called}), "ok"); got != "custom %!(BADWIDTH)ok" || called {
					a.Fatal(got)
				}
			case 3:
				f = "%v %.*s"
				if got := fmt.Sprintf(f, formattedError(1), errors.Join(fieldError{&called}), "ok"); got != "custom %!(BADPREC)ok" || called {
					a.Fatal(got)
				}
			case 4:
				err := fmt.Errorf("wrapped: %w", formattedError(7))
				if err.Error() != "wrapped: custom" || errors.Unwrap(err) != formattedError(7) {
					a.Fatal(err.Error())
				}
			case 5:
				if got := fmt.Sprintf("%s %q", formattedError(1), formattedError(2)); got != "custom \"custom\"" {
					a.Fatal(got)
				}
			}
		})
	}
	m, err := (ModelConfig{MaxInstructions: 10000}).Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 6 {
		if _, err := m.Explore(Options{Schedule: fmt.Sprintf("0,0.%d", i)}); err != nil {
			t.Error(err)
		}
	}
}
