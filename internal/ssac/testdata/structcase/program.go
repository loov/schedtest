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

func (c *cell[T]) get() T { return c.value }
func increment(a *st.Actor, n *int, step int) int {
	old := *n
	a.Step("apply")
	*n = old + step
	return old
}

func (p *pair) add(a *st.Actor, delta int) {
	p.left.mu.Lock()
	defer p.left.mu.Unlock()
	old := increment(a, &p.left.value, delta)
	p.right.value = old + delta
}

// Each helper unlocks before the next call. The caller's deferred
// unlock must survive both returns and the pause between them.
func Nested(s *st.Scenario) {
	var outer sync.Mutex
	var p pair
	s.Group("work", 2, func(a *st.Actor) {
		outer.Lock()
		defer outer.Unlock()
		delta := a.Index() + 1
		p.add(a, delta)
		a.Step("between")
		p.add(a, delta)
		if p.left.get() != p.right.get() {
			a.Fatal("wrong value")
		}
	})
	s.Invariant(func() bool { return p.left.get() <= 6 && p.right.get() <= 6 })
}

func choose(a *st.Actor, n int) int { return n + a.Choose("delta", 2) }
func update(a *st.Actor, x *int, n int) int {
	prior := increment(a, x, n)
	a.Step("saved")
	return prior + n
}

func Results(s *st.Scenario) {
	var p pair
	p.left.value = 2
	p.right.value = 4
	s.Go("update", func(a *st.Actor) {
		n := choose(a, 1)
		left := update(a, &p.left.value, n)
		right := update(a, &p.right.value, n)
		if left != 2+n || right != 4+n || left != p.left.get() || right != p.right.get() {
			a.Fatal("wrong results")
		}
	})
}

func recurse(p *pair) { recurse(p) }
func Recursive(s *st.Scenario) {
	var p pair
	s.Go("recurse", func(a *st.Actor) { recurse(&p) })
}
func release(mu *sync.Mutex) { mu.Unlock() }
func Other(s *st.Scenario) {
	var p pair
	s.Go("other", func(a *st.Actor) { p.left.mu.Lock(); release(&p.right.mu) })
}
func cleanup(p *pair) { defer func() { p.left.value++ }() }
func Closure(s *st.Scenario) {
	var p pair
	s.Go("defer", func(a *st.Actor) { cleanup(&p) })
}
func (p *pair) address() *int { return &p.left.value }
func Escape(s *st.Scenario) {
	var p pair
	s.Go("addr", func(a *st.Actor) {
		p.right.value = 7
		x := p.address()
		*p.address() = 1
		a.Step("held")
		*x++
		if p.left.value != 2 || p.right.value != 7 {
			panic("lost field address")
		}
	})
}

func Repeat(s *st.Scenario) {
	var p pair
	s.Go("loop", func(a *st.Actor) {
		sum := 0
		for i := 0; i < 2; i++ {
			sum += increment(a, &p.left.value, 1)
		}
		if sum != 1 || p.left.value != 2 {
			a.Fatal("wrong prior values")
		}
	})
}
func empty(*pair) {}
func Budget(s *st.Scenario) {
	var p pair
	s.Go("loop", func(a *st.Actor) {
		for i := 0; i < 100000; i++ {
			empty(&p)
			empty(&p)
			empty(&p)
			empty(&p)
			empty(&p)
			empty(&p)
		}
	})
}

type values struct {
	n    int
	set  bool
	text string
}

func Initialized(s *st.Scenario) {
	left := values{n: 2, set: true, text: "left"}
	right := values{n: 4}
	left, right = right, left
	left.n = 6
	s.Go("check", func(a *st.Actor) {
		if left.n != 6 || left.set || left.text != "" || right.n != 2 || !right.set || right.text != "left" {
			a.Fatal("wrong initial values")
		}
	})
}

func ArrayCopy(s *st.Scenario) {
	var x, y struct{ a [2]int }
	y.a[0] = 1
	x = y
	s.Go("array", func(a *st.Actor) { x.a[0]++ })
}
