package modeltest

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

type casPayload [2]int

// Keep the conversion inside a helper so the two calls box equal values
// separately, even though the arguments are constants at the call sites.
//
//go:noinline
func casBox[T any](x T) any { return x }

func TestAtomicValueInterference(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var v atomic.Value
		v.Store(casBox(casPayload{1, 2}))
		s.Go("replace", func(*schedtest.Actor) {
			v.Store(casBox(casPayload{1, 2}))
		})
		s.Go("compare", func(a *schedtest.Actor) {
			if v.CompareAndSwap(casPayload{1, 2}, casPayload{3, 4}) {
				a.Step("out/success")
			} else {
				a.Step("out/failure")
			}
		})
	}
	got := outcomes(t, setup, true)
	if !got["success "] || !got["failure "] {
		t.Errorf("want both results, got %v", got)
	}
	for _, cfg := range []schedtest.ModelConfig{{}, {SharedMemory: true}, {Mode: schedtest.ModelCompare}} {
		cfg.Check(t, setup, schedtest.Options{Verify: cfg.Mode != schedtest.ModelCompare})
	}
}

// An intervening store can replace the original box with an equal one.
// Even two conversions at the same instruction can allocate separate boxes.
func TestAtomicValueBoxes(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		type alias = atomic.Value
		var v alias
		var boxes [2]any
		for i := range boxes {
			boxes[i] = casBox(casPayload{5, 6})
		}
		v.Store(boxes[0])
		p := &v
		s.Go("swap", func(*schedtest.Actor) {
			prev := p.Swap(boxes[1])
			if prev != boxes[0] && prev != (casPayload{7, 8}) {
				panic("unexpected value")
			}
		})
		s.Go("compare", func(a *schedtest.Actor) {
			if p.CompareAndSwap(boxes[1], casPayload{7, 8}) {
				a.Step("out/success")
			} else {
				a.Step("out/failure")
			}
		})
	}
	got := outcomes(t, setup, true)
	if !got["success "] || !got["failure "] {
		t.Errorf("want both results, got %v", got)
	}
}

func TestAtomicValueSameBox(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var v atomic.Value
		value := casBox(casPayload{1, 2})
		other := casBox(casPayload{1, 2})
		v.Store(value)
		saved := v.Load()
		s.Go("restore", func(*schedtest.Actor) { v.Store(saved) })
		s.Go("compare", func(*schedtest.Actor) {
			// CAS must save the box it read, not the equal argument.
			if !v.CompareAndSwap(other, casPayload{3, 4}) {
				panic("same box failed")
			}
			if value != other || (map[any]int{value: 1})[other] != 1 {
				panic("identity changed equality")
			}
		})
	}
	schedtest.Check(t, setup, schedtest.Options{Verify: true})
}

func TestAtomicValueReusedStorage(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		type pointer struct{ p *int }
		p := new(int)
		var ptr, small, empty, constant, literal atomic.Value
		ptr.Store(pointer{p})
		small.Store(casBox(17))
		empty.Store(struct{}{})
		constant.Store(1000)
		literal.Store(casPayload{2, 3})
		s.Go("store", func(*schedtest.Actor) {
			ptr.Store(pointer{p})
			small.Store(casBox(17))
			empty.Store(struct{}{})
			constant.Store(1000)
			literal.Store(casPayload{2, 3})
		})
		s.Go("compare", func(*schedtest.Actor) {
			if !ptr.CompareAndSwap(pointer{p}, pointer{}) || !small.CompareAndSwap(17, 18) ||
				!empty.CompareAndSwap(struct{}{}, struct{}{}) || !constant.CompareAndSwap(1000, 2000) ||
				!literal.CompareAndSwap(casPayload{2, 3}, casPayload{}) {
				panic("unchanged data pointer")
			}
		})
	}
	schedtest.Check(t, setup, schedtest.Options{Verify: true})
}

// Both boxes are allocated by actors. Once the second CAS replaces the
// first box, only the suspended deferred call keeps that box alive.
func TestAtomicValueDeferred(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var v atomic.Value
		s.Go("replace", func(*schedtest.Actor) {
			v.CompareAndSwap(1000, casBox(1000))
		})
		s.Go("compare", func(a *schedtest.Actor) {
			v.Store(casBox(1000))
			defer func() {
				if v.Load() == 1000 {
					a.Step("out/failure")
				} else {
					a.Step("out/success")
				}
			}()
			defer v.CompareAndSwap(1000, 2000)
		})
	}
	got := outcomes(t, setup, true)
	if !got["success "] || !got["failure "] {
		t.Errorf("want both results, got %v", got)
	}
	schedtest.ModelConfig{SharedMemory: true}.Check(t, setup, schedtest.Options{Verify: true})
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, setup, schedtest.Options{})
}

func casRestore(s *schedtest.Scenario, saved, other any) {
	if saved != other || (map[any]int{saved: 1})[other] != 1 {
		panic("storage changed equality")
	}
	var v atomic.Value
	v.Store(saved)
	s.Go("compare", func(a *schedtest.Actor) {
		if v.CompareAndSwap(other, saved) {
			a.Step("success")
		} else {
			a.Step("failure")
		}
	})
	s.Go("replace", func(*schedtest.Actor) {
		v.Store(other)
		v.Store(saved)
	})
}

// A Locker can hold an unboxed mutex address. Do not follow it as
// a detached context when comparing map keys or struct fields.
func TestLockerValueEquality(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("compare", func(*schedtest.Actor) {
			type pair struct{ l sync.Locker }
			var x, y sync.Locker = new(sync.Mutex), new(sync.Mutex)
			if (pair{x}) == (pair{y}) || (map[sync.Locker]bool{x: true})[y] {
				panic("equal mutexes")
			}
		})
	})
}

func TestAtomicValueRestore(t *testing.T) {
	t.Run("complex", func(t *testing.T) {
		checkCASRestore(t, func(s *schedtest.Scenario) {
			casRestore(s, casBox(1+2i), casBox(1+2i))
		})
	})
	t.Run("context", func(t *testing.T) {
		checkCASRestore(t, func(s *schedtest.Scenario) {
			var ctx [2]context.Context
			for i := range ctx {
				ctx[i] = context.WithoutCancel(context.WithoutCancel(context.Background()))
			}
			if ctx[0] != ctx[1] || context.WithValue(ctx[0], ctx[0], 1).Value(ctx[1]) != 1 {
				panic("context identity")
			}
			casRestore(s, ctx[0], ctx[1])
		})
	})
	t.Run("bounds", func(t *testing.T) {
		checkCASRestore(t, func(s *schedtest.Scenario) {
			fail := func() { _ = []int{1}[2] }
			casRestore(s, catchPanic(fail), catchPanic(fail))
		})
	})
}

// A store count would reject the second schedule even though the
// pointer is back to the one CAS originally read.
func checkCASRestore(t *testing.T, setup func(*schedtest.Scenario)) {
	t.Helper()
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	compare, replace := schedtest.Choice{Actor: 0}, schedtest.Choice{Actor: 1}
	x := m.Resume(m.Initial, compare)
	x = m.Resume(x, replace) // start both actors
	x = m.Resume(x, compare) // read and compare
	x = m.Resume(x, replace)
	if got, _ := m.Offer(m.Resume(x, compare), 0); got != "failure" {
		t.Errorf("after replacement got %q", got)
	}
	y := m.Resume(x, replace)
	if got, _ := m.Offer(m.Resume(y, compare), 0); got != "success" {
		t.Errorf("after restoring original got %q", got)
	}
}
