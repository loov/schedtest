package modeltest

import (
	"errors"
	"fmt"
	"testing"

	"github.com/loov/schedtest"
)

type editOperands struct {
	a    []any
	next any
}

func (e editOperands) Error() string { e.a[1] = e.next; return "edit" }

type numericError int

func (numericError) Error() string { return "bad" }

func TestFormatOperandsChanged(t *testing.T) {
	for i := range 3 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			s.Go("format", func(*schedtest.Actor) {
				a := []any{nil, 0}
				switch i {
				case 0:
					a[0] = editOperands{a, numericError(7)}
					_ = fmt.Sprintf("%v %d", a...)
				case 1:
					a[0] = editOperands{a, (*wrappedError)(nil)}
					_ = fmt.Sprintln(a...)
				case 2:
					a[0] = editOperands{a, numericError(7)}
					_ = fmt.Errorf("%v %d", a...)
				}
			})
		})
		if err == nil {
			_, err = m.Explore(schedtest.Options{})
		}
		if !errors.As(err, new(schedtest.Limitation)) {
			t.Errorf("format %d: want limitation, got %v", i, err)
		}
	}
}

func TestFormatUpdatedError(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("format", func(*schedtest.Actor) {
			a := []any{nil, numericError(7)}
			a[0] = editOperands{a, 7}
			if got := fmt.Sprintf("%v %d", a...); got != "edit 7" {
				panic(got)
			}
			cause := codeError{7}
			a[0] = editOperands{a, cause}
			wrapped := fmt.Errorf("%v %w", a...)
			if wrapped.Error() != "edit code" || !errors.Is(wrapped, cause) {
				panic("wrong wrap")
			}
		})
	})
}
