package selectcase

import (
	"sync/atomic"

	st "github.com/loov/schedtest"
)

// The named constant and the inner panic have the same printed value.
// Each deferred store suspends, including the one after the final panic.
func Replacement(s *st.Scenario) {
	var count atomic.Int32
	data := []int{9}
	s.Go("run", func(a *st.Actor) {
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

func RecoverReplacement(s *st.Scenario) {
	s.Go("run", func(*st.Actor) {
		defer consume()
		defer latePanic()
		panic("body")
	})
}

// The deferred panic replaces a normal return and is itself recovered.
// Only one actor exit should remain after expanding RunDefers.
func RecoverOnReturn(s *st.Scenario) {
	s.Go("run", func(a *st.Actor) {
		defer consume()
		defer latePanic()
		a.Step("before return")
	})
}

func ReplaceRecovery(s *st.Scenario) {
	s.Go("run", func(*st.Actor) {
		defer latePanic()
		defer consume()
		panic("body")
	})
}

func LateEffect(s *st.Scenario) {
	s.Go("run", func(a *st.Actor) {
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

func LateCall(s *st.Scenario) {
	s.Go("run", func(*st.Actor) {
		defer ignoredEffect()
		panic("body")
	})
}

func RepeatedPanic(s *st.Scenario) {
	s.Go("run", func(*st.Actor) {
		for range 2 {
			defer latePanic()
		}
		panic(2)
	})
}

func LatePointer(s *st.Scenario) {
	s.Go("run", func(*st.Actor) {
		defer func() { panic((*int)(nil)) }()
		panic(1)
	})
}

func raiseOnReturn(a *st.Actor) {
	defer latePanic()
	a.Step("later")
}

func HelperReplacement(s *st.Scenario) {
	s.Go("run", func(a *st.Actor) {
		raiseOnReturn(a)
		a.Step("after")
	})
}

func ConditionalReplacement(s *st.Scenario) {
	s.Go("run", func(a *st.Actor) {
		if a.Choose("attach", 2) == 1 {
			defer latePanic()
		}
		a.Step("after")
		panic(1)
	})
}

func panicNilError(a *st.Actor) {
	var err error
	a.Step("before")
	panic(err)
}

func NilAfterCleanup(s *st.Scenario) {
	var value atomic.Int32
	s.Go("run", func(a *st.Actor) {
		defer value.Store(1)
		panicNilError(a)
	})
}
