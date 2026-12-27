package structcase

import (
	"sync"

	st "github.com/loov/schedtest"
)

type cell[T any] struct {
	mu    sync.Mutex
	value T
}
type count = cell[int]
type pair struct {
	left, right count
	seen        [2]bool
}

func Fields(s *st.Scenario) {
	var p pair
	p.left.value = 3
	p.right.value = 5
	s.Group("update", 2, func(a *st.Actor) {
		p.left.mu.Lock()
		defer p.left.mu.Unlock()
		next := &p.left.value
		v := *next
		a.Step("apply")
		*next = v + 1
		p.right.value--
		if p.left.value+p.right.value != 8 {
			a.Fatal("wrong sum")
		}
		if p.seen[a.Index()] {
			a.Fatal("duplicate")
		}
		p.seen[a.Index()] = true
	})
	s.Invariant(func() bool { return p.left.value <= 5 && p.right.value >= 3 })
}

func Loop(s *st.Scenario) {
	var x struct{ n int }
	s.Go("loop", func(a *st.Actor) {
		for i := 0; i < 2; i++ {
			x.n++
			a.Step("next")
		}
		if x.n != 2 {
			a.Fatal("wrong sum")
		}
	})
}

func Copy(s *st.Scenario) {
	var x, y struct{ n int }
	s.Go("copy", func(a *st.Actor) { x = y })
	s.Invariant(func() bool { return x.n == 0 })
}

func WrongLock(s *st.Scenario) {
	var p pair
	s.Go("different", func(a *st.Actor) { p.left.mu.Lock(); p.right.mu.Unlock() })
}

func Mutable(s *st.Scenario) {
	var x struct{ next *int }
	s.Go("pointer", func(a *st.Actor) { x.next = nil })
}

//schedtest:invariant g.n >= 0
type guarded struct{ n int }

func Contract(s *st.Scenario) {
	var x struct{ inner guarded }
	s.Go("guarded", func(a *st.Actor) { x.inner.n-- })
}

//schedtest:lockorder ordered.mu by id

type ordered struct {
	mu sync.Mutex
	id int
}

func Ordered(s *st.Scenario) {
	var x ordered
	s.Go("ordered", func(a *st.Actor) { x.mu.Lock(); x.mu.Unlock() })
}
