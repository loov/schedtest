package modeltest

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

type editChildren struct{ children []error }

func (*editChildren) Error() string { return "edit" }
func (e *editChildren) Is(target error) bool {
	e.children[1] = target
	return false
}
func (e *editChildren) As(target any) bool {
	e.children[1] = childError(5)
	return false
}

type childError int

func (childError) Error() string { return "child" }

func TestJoinLiveChildren(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			x := new(editChildren)
			err := errors.Join(x, errors.New("old"))
			x.children = err.(interface{ Unwrap() []error }).Unwrap()
			if !errors.Is(err, errors.New("new")) {
				panic("Is missed edit")
			}
			var child childError
			if !errors.As(err, &child) || child != 5 {
				panic("As missed edit")
			}
		})
	}, schedtest.Options{})
}
