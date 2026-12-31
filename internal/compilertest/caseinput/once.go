package caseinput

import (
	"sync"
	"sync/atomic"

	"github.com/loov/schedtest"
)

type onceAlias = sync.Once

func runOnce[T any](once *onceAlias, f func()) { once.Do(f) }

// The second call must wait for the first callback to return, even
// when a different actor gets there while the initializer is paused.
func OnceStep(s *schedtest.Scenario) {
	var once onceAlias
	n := 0
	s.Group("worker", 2, func(a *schedtest.Actor) {
		runOnce[int](&once, func() { a.Step("init"); n++ })
		once.Do(func() { n++ })
		if n != 1 {
			panic("once returned early")
		}
	})
	s.Invariant(func() bool { return n <= 1 })
}

func OnceAtomic(s *schedtest.Scenario) {
	var once sync.Once
	var n atomic.Int64
	s.Group("worker", 2, func(*schedtest.Actor) {
		once.Do(func() { n.Add(1) })
		if n.Load() != 1 {
			panic("once returned early")
		}
	})
}

func oncePanic(s *schedtest.Scenario) {
	var once sync.Once
	s.Go("actor", func(*schedtest.Actor) { once.Do(func() { panic(1) }) })
}

func onceNil(s *schedtest.Scenario) {
	var once sync.Once
	s.Go("actor", func(*schedtest.Actor) { once.Do(nil) })
}

func onceFault(s *schedtest.Scenario) {
	var once sync.Once
	n := 0
	s.Go("actor", func(*schedtest.Actor) { once.Do(func() { n = 1 / n }) })
}

func onceDefer(s *schedtest.Scenario) {
	var once sync.Once
	s.Go("actor", func(*schedtest.Actor) { defer once.Do(func() {}) })
}

func onceNested(s *schedtest.Scenario) {
	var once sync.Once
	s.Go("actor", func(*schedtest.Actor) { once.Do(func() { once.Do(func() {}) }) })
}

func firstInit()  {}
func secondInit() {}

func onceAlternatives(s *schedtest.Scenario) {
	var once sync.Once
	s.Go("actor", func(*schedtest.Actor) {
		runOnce[int](&once, firstInit)
		runOnce[int](&once, secondInit)
	})
}

func OnceRepeated(s *schedtest.Scenario) {
	var once sync.Once
	s.Go("actor", func(*schedtest.Actor) {
		runOnce[int](&once, firstInit)
		runOnce[int](&once, firstInit)
	})
}
