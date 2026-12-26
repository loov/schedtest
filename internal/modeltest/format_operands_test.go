package modeltest

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func excessiveOperands() []any {
	x := strings.Repeat("x", 1<<20)
	args := make([]any, 66)
	for i := range 65 {
		args[i] = x
	}
	// The text limit already applies before the next error is formatted.
	err := errors.Join(errors.New("last"))
	err.(interface{ Unwrap() []error }).Unwrap()[0] = err
	args[65] = err
	return args
}

func TestOperandLimitBeforeNextError(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("fmt", func(a *schedtest.Actor) { a.Step(fmt.Sprint(excessiveOperands()...)) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "fmt operand text exceeds") {
		t.Errorf("got %v", err)
	}
}

// TestOperandLimitInFailure checks that an assertion prints the type of an
// operand past the text limit and still fails as a violation.
func TestOperandLimitInFailure(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("fatal", func(a *schedtest.Actor) { a.Fatal(excessiveOperands()...) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var broken schedtest.Violation
	if !errors.As(err, &broken) || !strings.Contains(string(broken), "(string) (error)") {
		t.Errorf("got %.300v", err)
	}
}
