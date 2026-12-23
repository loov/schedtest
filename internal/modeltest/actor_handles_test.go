package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestScenarioHandle(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		if s == nil {
			panic("nil scenario")
		}
		s.Go("", func(*schedtest.Actor) {
			if s == nil {
				panic("lost scenario")
			}
		})
	}, schedtest.Options{})
}

func TestSetupChildIndex(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			if a.Index() != 0 {
				panic("first")
			}
		})
		go func() {}()
		s.Go("", func(a *schedtest.Actor) {
			if a.Index() != 1 {
				panic("second")
			}
		})
	}, schedtest.Options{})
}

func mustPanicActor(fn func()) {
	defer func() {
		if recover() == nil {
			panic("nil actor did not panic")
		}
	}()
	fn()
}

func TestNilActor(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			var a *schedtest.Actor
			mustPanicActor(func() { _ = a.Index() })
			mustPanicActor(func() { a.Step("step") })
			mustPanicActor(func() { _ = a.Choose("choose", 2) })
			mustPanicActor(func() { _ = a.ChooseNamed("named", []string{"left", "right"}) })
		})
	}, schedtest.Options{})
}
