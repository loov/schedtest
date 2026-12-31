package structcase

import (
	"runtime"
	"sync"

	"github.com/loov/schedtest"
)

type payloadNumber int

func raiseNumber[T ~int](n T) { panic(n) }

// Keep the results across a pause. The named value has the same
// representation as the integer, but must fail the int assertion.
func PayloadTypes(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		i := a.Choose("exit", 6)
		var got any
		func() {
			defer func() { got = recover() }()
			switch i {
			case 0:
				return
			case 1:
				panic(payloadNumber(2))
			case 2:
				raiseNumber(i)
			case 3:
				panic("2")
			case 4:
				_ = 1 / (i - 4)
			default:
				raiseNumber(i)
			}
		}()
		a.Step("result")
		if (got == nil) != (i == 0) || (got == 2) != (i == 2) || (payloadNumber(2) == got) != (i == 1) || (got != "2") != (i != 3) {
			panic("bad equality")
		}
		n, ok := got.(int)
		if ok != (i == 2 || i == 5) || ok && n != i || !ok && n != 0 {
			panic("bad assertion")
		}
		if text, ok := got.(string); ok != (i == 3) || ok && text != "2" || !ok && text != "" {
			panic("bad text")
		}
	})
}

// An earlier unlock must run after the replacement has been recovered.
// The ordinary return already has an edge to the caller. A fault needs
// a new one. The final lock checks the unlock on both paths.
func PayloadReplacement(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("caller", func(a *schedtest.Actor) {
		var got any
		func() {
			mu.Lock()
			defer mu.Unlock()
			defer func() { got = recover() }()
			defer func() { panic("new") }()
			i := a.Choose("exit", 3)
			if i == 1 {
				panic("old")
			}
			_ = 1 / (i - 2)
		}()
		mu.Lock()
		if got != "new" {
			panic("lost replacement")
		}
		mu.Unlock()
	})
}

// A normal return stores nil. A nil interface panic is a runtime
// error like a divide fault. An explicit string with identical text
// must not satisfy the runtime.Error assertion.
func PayloadRuntime(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		i := a.Choose("exit", 5)
		var got any
		func() {
			defer func() { got = recover() }()
			switch i {
			case 0:
				return
			case 1:
				panic(nil)
			case 2:
				var e error
				panic(e)
			case 3:
				_ = 1 / (i - 3)
			default:
				panic("panic called with nil argument")
			}
		}()
		a.Step("result")
		_, ok := got.(runtime.Error)
		_, err := got.(error)
		if (got == nil) != (i == 0) || ok != (i > 0 && i < 4) || ok != err {
			panic("wrong runtime fault")
		}
	})
}

func TextPanic(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("caller", func(a *schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		text := "hello"
		if a.Choose("language", 2) == 1 {
			text = "世界"
		}
		a.Step("say")
		if len(text) > 0 {
			panic(text)
		}
	})
}

// A paused cleanup must resume in the recovering helper even when its
// caller has its own pending cleanup.
func PayloadPaused(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		defer func() { a.Step("outer") }()
		var got any
		func() {
			defer func() { a.Step("inner") }()
			defer func() { got = recover() }()
			panic(3)
		}()
		if got != 3 {
			panic("lost recovery")
		}
		a.Step("continued")
	})
}
