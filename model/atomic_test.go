package model_test

import (
	"sync/atomic"
	"testing"
	"unsafe"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/model"
)

func TestAtomic(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var count atomic.Int32
		var won atomic.Bool
		var status uint32
		count.Store(2147483647)
		s.Go("update", func() {
			defer atomic.StoreUint32(&status, 7)
			if count.Add(1) != -2147483648 || count.Swap(2) != -2147483648 {
				panic("wrap")
			}
			if !count.CompareAndSwap(2, 1) || count.Or(2) != 1 || count.And(1) != 3 {
				panic("bits")
			}
			won.Store(true)
		})
		s.Go("observe", func() {
			if atomic.LoadUint32(&status) == 7 && (!won.Load() || count.Load() != 1) {
				panic("publication")
			}
		})
	}
	m, err := model.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	st := m.Search(t, schedtest.Options{DPOR: true, Verify: true})
	if st.Steps < 10 {
		t.Fatal(st)
	}
}

func TestAtomicPointer(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var p atomic.Pointer[item]
		s.Go(func(a *schedtest.Actor) {
			p.Store(&item{n: 5})
			x := &item{n: 7}
			p.Store(x)
			a.Step("relocate")
			if p.Load() != x || p.Load().n != 7 || !p.CompareAndSwap(x, nil) || p.Swap(nil) != nil {
				panic("lost pointer")
			}
		})
	}
	for _, cfg := range []model.Config{{}, {Compare: true}} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		m.Search(t, schedtest.Options{})
	}
}

func TestNodePublication(t *testing.T) {
	type node struct {
		next unsafe.Pointer
		n    int
	}
	for _, cfg := range []model.Config{{}, {Compare: true}} {
		m, err := cfg.Compile(func(s *schedtest.Scenario) {
			var head unsafe.Pointer
			s.Go(func() {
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

func TestPointerReinterpretation(t *testing.T) {
	_, err := model.Compile(func(s *schedtest.Scenario) {
		s.Go(func() {
			var x int64
			p := unsafe.Pointer(&x)
			*(*uint64)(p) = 1
		})
	})
	if err == nil {
		t.Fatal("accepted different layouts through unsafe.Pointer")
	}
}
