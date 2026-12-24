package modeltest

import (
	"errors"
	"runtime"
	"testing"

	"github.com/loov/schedtest"
)

func assertString[T any](v T) { _ = any(v).(string) }

func TestAssertionPanicType(t *testing.T) {
	type alias = runtime.TypeAssertionError
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("recover", func(a *schedtest.Actor) {
			var prev *alias
			for range 2 {
				v := catchPanic(func() { assertString(1) })
				a.Step("caught")
				p, ok := v.(*alias)
				if !ok || p == nil || p == prev {
					panic("expected fresh *runtime.TypeAssertionError")
				}
				prev = p
				p.RuntimeError()
				var target *alias
				if !errors.As(v.(error), &target) || target != p || p.Error() != v.(runtime.Error).Error() || p.Error() != "interface conversion: interface {} is int, not string" {
					panic("lost assertion details")
				}
				if catchPanic(func() { panic(p) }) != v {
					panic("rethrow changed value")
				}
			}
		})
	}, schedtest.Options{})
}

func TestReplayAssertionPanic(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("panic", func(a *schedtest.Actor) {
			v := catchPanic(func() { assertString(1) })
			a.Step("caught")
			panic(v.(*runtime.TypeAssertionError))
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(schedtest.Options{})
	r, err := m.ReplayNative(t, failure)
	if err != nil || !r.Reproduced {
		t.Fatal(failure, r.Native, err)
	}
}

func TestZeroAssertionPanic(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("zero", func(a *schedtest.Actor) {
			p := new(runtime.TypeAssertionError)
			for _, v := range []any{p, (*runtime.TypeAssertionError)(nil)} {
				if catchPanic(func() { panic(v) }) != v {
					panic("changed panic")
				}
			}
			if catchPanic(func() { panic(p) }) != p {
				panic("changed pointer")
			}
			if catchPanic(func() { _ = p.Error() }) == nil {
				panic("Error returned")
			}
		})
	}, schedtest.Options{})
}

func firstAssertion() *runtime.TypeAssertionError {
	type X int
	return catchPanic(func() { assertString(X(1)) }).(*runtime.TypeAssertionError)
}

func secondAssertion() *runtime.TypeAssertionError {
	type X int
	return catchPanic(func() { assertString(X(1)) }).(*runtime.TypeAssertionError)
}

func TestAssertionValue(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		var saved runtime.TypeAssertionError
		s.Go("compare", func(a *schedtest.Actor) {
			p := firstAssertion()
			saved = *p
			keys := map[runtime.TypeAssertionError]bool{saved: true}
			a.Step("saved")
			q := secondAssertion()
			if p.Error() != q.Error() || saved == *q || keys[*q] {
				panic("merged distinct assertion errors")
			}
			if r := firstAssertion(); saved != *r || !keys[*r] {
				panic("split equal assertion errors")
			}
		})
	}, schedtest.Options{})
}
