package selectcase

import (
	"sync/atomic"

	"github.com/loov/schedtest"
)

// The named constant and the inner panic have the same printed value.
// Each deferred store suspends, including the one after the final panic.
func Replacement(s *schedtest.Scenario) {
	var count atomic.Int32
	data := []int{9}
	s.Go("run", func(a *schedtest.Actor) {
		defer count.Store(1)
		defer func() { panic(panicAlias(3)) }()
		defer count.Store(2)
		defer latePanic()
		exit := a.Choose("exit", 4)
		switch exit {
		case 1:
			panic("body")
		case 2:
			_ = data[exit]
		case 3:
			_ = 1 / (exit - 3)
		}
	})
}

func RecoverReplacement(s *schedtest.Scenario) {
	s.Go("run", func(*schedtest.Actor) {
		defer consume()
		defer latePanic()
		panic("body")
	})
}

// The deferred panic replaces a normal return and is itself recovered.
// Only one actor exit should remain after expanding RunDefers.
func RecoverOnReturn(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		defer consume()
		defer latePanic()
		a.Step("before return")
	})
}

func ReplaceRecovery(s *schedtest.Scenario) {
	s.Go("run", func(*schedtest.Actor) {
		defer latePanic()
		defer consume()
		panic("body")
	})
}

func LateEffect(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		defer func() {
			a.Step("later")
			panic(1)
		}()
		panic(2)
	})
}

func ignoredEffect() {
	consume()
	panic("changed")
}

func LateCall(s *schedtest.Scenario) {
	s.Go("run", func(*schedtest.Actor) {
		defer ignoredEffect()
		panic("body")
	})
}

func RepeatedPanic(s *schedtest.Scenario) {
	s.Go("run", func(*schedtest.Actor) {
		for range 2 {
			defer latePanic()
		}
		panic(2)
	})
}

func LatePointer(s *schedtest.Scenario) {
	s.Go("run", func(*schedtest.Actor) {
		defer func() { panic((*int)(nil)) }()
		panic(1)
	})
}

func raiseOnReturn(a *schedtest.Actor) {
	defer latePanic()
	a.Step("later")
}

func HelperReplacement(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		raiseOnReturn(a)
		a.Step("after")
	})
}

func ConditionalReplacement(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		if a.Choose("attach", 2) == 1 {
			defer latePanic()
		}
		a.Step("after")
		panic(1)
	})
}

func panicNilError(a *schedtest.Actor) {
	var err error
	a.Step("before")
	panic(err)
}

func NilAfterCleanup(s *schedtest.Scenario) {
	var value atomic.Int32
	s.Go("run", func(a *schedtest.Actor) {
		defer value.Store(1)
		panicNilError(a)
	})
}
