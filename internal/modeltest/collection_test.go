package modeltest

import (
	"context"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type number interface{ Value() int }
type item struct{ n int }

func (it *item) Value() int { return it.n }

func TestBackingRoots(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		m := make(map[int]number)
		q := make(chan *item, 2)
		s.Go("producer", func(a *schedtest.Actor) {
			// A discarded object forces the collector to change addresses.
			m[0] = &item{n: 99}
			m[1] = &item{n: 7}
			delete(m, 0)
			q <- &item{n: 11}
			a.Step("collect")
			if m[1].Value() != 7 || (<-q).Value() != 11 {
				panic("lost fixed root")
			}
			tmp := map[int]*item{4: {n: 21}, 3: {n: 20}}
			inner := make(chan number, 1)
			inner <- &item{n: 22}
			for k, v := range tmp {
				a.Step("iteration")
				if v != tmp[k] || v.n != k+17 {
					panic("lost alias")
				}
			}
			if (<-inner).Value() != 22 {
				panic("lost dynamic root")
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

func TestReclaimBackingStores(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			for {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				<-ctx.Done()
				q := make(chan int, 1)
				q <- 3
				a.Step("loop")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	st := m.Search(t, schedtest.Options{MaxSteps: 20})
	if !st.Complete || st.States > 6 {
		t.Fatal(st)
	}
}

// Dropping a preceding object moves a mutex while another actor is
// parked on it. The saved guard and its frame must follow the same lock.
func TestMoveParkedMutex(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var first, second *sync.Mutex
		var released bool
		ready := make(chan struct{})
		s.Go("", func(a *schedtest.Actor) {
			first = new(sync.Mutex)
			second = new(sync.Mutex)
			second.Lock()
			close(ready)
			a.Step("drop")
			first = nil
			a.Step("release")
			released = true
			second.Unlock()
		})
		s.Go("", func(*schedtest.Actor) {
			<-ready
			second.Lock()
			if !released {
				panic("waiter entered before release")
			}
			second.Unlock()
		})
		s.Invariant(func() bool { return first == nil || first != second })
	}
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		m.Search(t, schedtest.Options{})
	}
}
