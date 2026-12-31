package structcase

import "github.com/loov/schedtest"

func deferredPair(a *schedtest.Actor, n int) (x, y int) {
	defer func() {
		a.Step("combine")
		x = 2*x + y
	}()
	defer func() {
		x, y = y, x
		y += a.Choose("delta", 2)
	}()
	if n == 0 {
		return 1, 2
	}
	u, v := deferredPair(a, n-1)
	return u + n, v + 2*n
}

// Keep the first pair live while the second call runs its own defers.
func DeferredPair(s *schedtest.Scenario) {
	var results [4]int
	s.Go("caller", func(a *schedtest.Actor) {
		x, y := deferredPair(a, 2)
		u, v := deferredPair(a, 0)
		results[0], results[1], results[2], results[3] = x, y, u, v
	})
}

func deferredElement(a *schedtest.Actor, n int, p *int) (x int) {
	defer func() {
		a.Step("adjust")
		x++
	}()
	if n == 0 {
		return 0
	}
	v := deferredElement(a, n-1, p)
	*p += v
	return v
}

// A second publication can move the saved address while a child's
// deferred increment holds up the store through that address.
func DeferredElement(s *schedtest.Scenario) {
	data := []int{1, 7}
	s.Group("writer", 2, func(a *schedtest.Actor) {
		i := a.Index()
		saved := []int{1, 7 + i}
		data = saved
		view := saved[1:]
		x := deferredElement(a, 2, &saved[1])
		a.Step("returned")
		if x != 3 || view[0] != 10+i {
			panic("lost deferred result or saved address")
		}
	})
	s.Invariant(func() bool { return data[0] == 1 })
}
