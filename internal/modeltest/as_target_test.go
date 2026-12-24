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

type savedTarget struct{ saved *matchResult }

func (*savedTarget) Error() string { return "save" }

func (s *savedTarget) As(out any) bool {
	s.saved = out.(*matchResult)
	*s.saved = 1
	return false
}

func TestAsTypeSavedTarget(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("match", func(*schedtest.Actor) {
			first := new(savedTarget)
			for _, tc := range []struct {
				last          error
				result, saved matchResult
			}{{matchResult(2), 2, 1}, {writeTarget(true), 4, 4}} {
				err := errors.Join(first, errors.Join(tc.last))
				got, ok := errors.AsType[matchResult](err)
				if !ok || got != tc.result || *first.saved != tc.saved {
					panic("wrong AsType target")
				}
				var out matchResult
				if !errors.As(err, &out) || first.saved != &out || out != got {
					panic("wrong As target")
				}
			}
		})
	})
}
