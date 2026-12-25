package modeltest

import (
	"math"
	"sync/atomic"
	"testing"
	"unsafe"

	"github.com/loov/schedtest"
)

// TestAtomic exercises integer overflow, exchanges and bitwise updates on
// modeled atomics.
func TestAtomic(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var count atomic.Int32
		var won atomic.Bool
		var status atomic.Uint32
		count.Store(2147483647)
		s.Go("update", func(*schedtest.Actor) {
			defer status.Store(7)
			if count.Add(1) != -2147483648 || count.Swap(2) != -2147483648 {
				panic("wrap")
			}
			if !count.CompareAndSwap(2, 1) || count.Or(2) != 1 || count.And(1) != 3 {
				panic("bits")
			}
			won.Store(true)
		})
		s.Go("observe", func(*schedtest.Actor) {
			if status.Load() == 7 && (!won.Load() || count.Load() != 1) {
				panic("publication")
			}
		})
	}
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	st := m.Search(t, schedtest.Options{Reduction: schedtest.ReductionDPOR, Verify: true})
	if st.Steps < 10 {
		t.Fatal(st)
	}
}

// TestAtomicPointer checks pointer identity through atomic loads, swaps and
// comparisons.
func TestAtomicPointer(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var p atomic.Pointer[item]
		s.Go("", func(a *schedtest.Actor) {
			p.Store(&item{n: 5})
			x := &item{n: 7}
			p.Store(x)
			a.Step("relocate")
			if p.Load() != x || p.Load().n != 7 || !p.CompareAndSwap(x, nil) || p.Swap(nil) != nil {
				panic("lost pointer")
			}
		})
	}
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		m.Search(t, schedtest.Options{})
	}
}

// TestNodePublication checks that publishing a node also preserves the link to
// its successor.
func TestNodePublication(t *testing.T) {
	// node keeps the next link in an unsafe.Pointer so the model must trace it
	// across publication.
	type node struct {
		next unsafe.Pointer
		n    int
	}
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		m, err := cfg.Compile(func(s *schedtest.Scenario) {
			var head unsafe.Pointer
			s.Go("", func(*schedtest.Actor) {
				atomic.StorePointer(&head, unsafe.Pointer(&node{n: 1}))
				atomic.StorePointer(&head, unsafe.Pointer(&node{n: 2}))
				x := &node{n: 3}
				x.next = atomic.SwapPointer(&head, unsafe.Pointer(x))
				y := (*node)(atomic.LoadPointer(&head))
				if y != x || (*node)(y.next).n != 2 {
					panic("broken link")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		m.Search(t, schedtest.Options{})
	}
}

// TestPointerReinterpretation rejects unsafe conversions between incompatible
// heap layouts.
func TestPointerReinterpretation(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			var x int64
			p := unsafe.Pointer(&x)
			*(*uint64)(p) = 1
		})
	})
	if err == nil {
		t.Fatal("accepted different layouts through unsafe.Pointer")
	}
}

// TestAtomicValue checks the dynamic type and identity of values stored
// through atomic.Value.
func TestAtomicValue(t *testing.T) {
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		m, err := cfg.Compile(func(s *schedtest.Scenario) {
			var v atomic.Value
			s.Go("", func(*schedtest.Actor) {
				if v.Load() != nil {
					panic("initial value")
				}
				ptr := &item{n: 2}
				if !v.CompareAndSwap(nil, ptr) || v.Load().(*item) != ptr {
					panic("CAS")
				}
				defer v.Store(&item{n: 4})
				if v.Swap(&item{n: 3}).(*item) != ptr {
					panic("old value")
				}
			})
			s.Go("", func(*schedtest.Actor) {
				x := v.Load()
				if x != nil {
					if _, ok := x.(int); ok {
						panic("type")
					}
					if n := x.(*item).n; n < 2 || n > 4 {
						panic("value")
					}
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		m.Search(t, schedtest.Options{})
	}
}

func TestNilValueArgumentOrder(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("value", func(a *schedtest.Actor) {
			var v *atomic.Value
			panicProgram(a, "sync/atomic: store of nil value into Value", func() { v.Store(nil) })
			panicProgram(a, "sync/atomic: swap of nil value into Value", func() { v.Swap(nil) })
			panicProgram(a, "sync/atomic: compare and swap of nil value into Value", func() { v.CompareAndSwap(1, nil) })
			panicProgram(a, "sync/atomic: compare and swap of inconsistently typed values", func() { v.CompareAndSwap(1, "str") })
			panicProgram(a, nilText, func() { v.Store(1) })
		})
	}, schedtest.Options{})
}

func TestAtomicValueEquality(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("compare", func(a *schedtest.Actor) {
			type box struct {
				N int
				A [1]atomic.Value
			}
			var x, y box
			x.A[0].Store(math.Copysign(0, -1))
			y.A[0].Store(0.0)
			if x != y || x.A[0] != y.A[0] {
				panic("signed zero")
			}
			x.A[0].Store(math.NaN())
			if x == x || x.A[0] == x.A[0] {
				panic("equal NaNs")
			}
			var z box
			z.A[0].Store([]int{1})
			const want = "runtime runtime error: comparing uncomparable type []int"
			panicProgram(a, want, func() { _ = z.A[0] == z.A[0] })
			panicProgram(a, want, func() { _ = z == z })
		})
	}
	schedtest.Both(t, setup)
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, setup, schedtest.Options{})
}
