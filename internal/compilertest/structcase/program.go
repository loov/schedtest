package structcase

import (
	"sync"

	"github.com/loov/schedtest"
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

func Fields(s *schedtest.Scenario) {
	var p pair
	p.left.value = 3
	p.right.value = 5
	s.Group("update", 2, func(a *schedtest.Actor) {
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

func Loop(s *schedtest.Scenario) {
	var x struct{ n int }
	s.Go("loop", func(a *schedtest.Actor) {
		for i := 0; i < 2; i++ {
			x.n++
			a.Step("next")
		}
		if x.n != 2 {
			a.Fatal("wrong sum")
		}
	})
}

func Copy(s *schedtest.Scenario) {
	var x, y struct{ n int }
	s.Go("copy", func(a *schedtest.Actor) { x = y })
	s.Invariant(func() bool { return x.n == 0 })
}

func WrongLock(s *schedtest.Scenario) {
	var p pair
	s.Go("different", func(a *schedtest.Actor) { p.left.mu.Lock(); p.right.mu.Unlock() })
}

func Mutable(s *schedtest.Scenario) {
	var x struct{ next *int }
	s.Go("pointer", func(a *schedtest.Actor) { x.next = nil })
}

//schedtest:invariant g.n >= 0
type guarded struct{ n int }

func Contract(s *schedtest.Scenario) {
	var x struct{ inner guarded }
	s.Go("guarded", func(a *schedtest.Actor) { x.inner.n-- })
}

//schedtest:lockorder ordered.mu by id

type ordered struct {
	mu sync.Mutex
	id int
}

func Ordered(s *schedtest.Scenario) {
	var x ordered
	s.Go("ordered", func(a *schedtest.Actor) { x.mu.Lock(); x.mu.Unlock() })
}

func (c *cell[T]) get() T { return c.value }
func increment(a *schedtest.Actor, n *int, step int) int {
	old := *n
	a.Step("apply")
	*n = old + step
	return old
}

func (p *pair) add(a *schedtest.Actor, delta int) {
	p.left.mu.Lock()
	defer p.left.mu.Unlock()
	old := increment(a, &p.left.value, delta)
	p.right.value = old + delta
}

// Each helper unlocks before the next call. The caller's deferred
// unlock must survive both returns and the pause between them.
func Nested(s *schedtest.Scenario) {
	var outer sync.Mutex
	var p pair
	s.Group("work", 2, func(a *schedtest.Actor) {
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

func choose(a *schedtest.Actor, n int) int { return n + a.Choose("delta", 2) }
func update(a *schedtest.Actor, x *int, n int) int {
	prior := increment(a, x, n)
	a.Step("saved")
	return prior + n
}

func Results(s *schedtest.Scenario) {
	var p pair
	p.left.value = 2
	p.right.value = 4
	s.Go("update", func(a *schedtest.Actor) {
		n := choose(a, 1)
		left := update(a, &p.left.value, n)
		right := update(a, &p.right.value, n)
		if left != 2+n || right != 4+n || left != p.left.get() || right != p.right.get() {
			a.Fatal("wrong results")
		}
	})
}

func recurse(p *pair) { recurse(p) }
func Recursive(s *schedtest.Scenario) {
	var p pair
	s.Go("recurse", func(a *schedtest.Actor) { recurse(&p) })
}
func release(mu *sync.Mutex) { mu.Unlock() }
func Other(s *schedtest.Scenario) {
	var p pair
	s.Go("other", func(a *schedtest.Actor) { p.left.mu.Lock(); release(&p.right.mu) })
}
func cleanup(p *pair) { defer func() { p.left.value++ }() }
func Closure(s *schedtest.Scenario) {
	var p pair
	s.Go("defer", func(a *schedtest.Actor) { cleanup(&p) })
}
func (p *pair) address() *int { return &p.left.value }
func Escape(s *schedtest.Scenario) {
	var p pair
	s.Go("addr", func(a *schedtest.Actor) {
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

func Repeat(s *schedtest.Scenario) {
	var p pair
	s.Go("loop", func(a *schedtest.Actor) {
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
func Budget(s *schedtest.Scenario) {
	var p pair
	s.Go("loop", func(a *schedtest.Actor) {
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

func Initialized(s *schedtest.Scenario) {
	left := values{n: 2, set: true, text: "left"}
	right := values{n: 4}
	left, right = right, left
	left.n = 6
	s.Go("check", func(a *schedtest.Actor) {
		if left.n != 6 || left.set || left.text != "" || right.n != 2 || !right.set || right.text != "left" {
			a.Fatal("wrong initial values")
		}
	})
}

func ArrayCopy(s *schedtest.Scenario) {
	var x, y struct{ a [2]int }
	y.a[0] = 1
	x = y
	s.Go("array", func(a *schedtest.Actor) { x.a[0]++ })
}
