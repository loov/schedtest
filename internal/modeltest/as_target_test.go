package modeltest

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

type matchResult int

func (matchResult) Error() string { return "match" }

type writeTarget bool

func (writeTarget) Error() string { return "write" }
func (w writeTarget) As(out any) bool {
	*out.(*matchResult) = 4
	return bool(w)
}

func TestAsTypeFailedTarget(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			var result matchResult
			if errors.As(writeTarget(false), &result) || result != 4 {
				panic("lost write")
			}
			if e, ok := errors.AsType[matchResult](writeTarget(false)); e != 0 || ok {
				panic("failed match")
			}
			if e, ok := errors.AsType[matchResult](writeTarget(true)); e != 4 || !ok {
				panic("successful match")
			}
		})
	}, schedtest.Options{})
}
