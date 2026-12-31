package structcase

import (
	"sync"

	"github.com/loov/schedtest"
)

func split[T ~int](a *schedtest.Actor, n T) (T, bool) {
	first := a.Choose("first", 2)
	a.Step("between")
	return n + T(first), first != 0
}

func double(a *schedtest.Actor, n int) (bool, int) {
	v, ok := split(a, n)
	a.Step("save")
	return ok, v * 2
}

// Two copies of the same call site must have distinct result registers.
// Keep both results from the first alive through the second call.
func Multi(s *schedtest.Scenario) {
	s.Go("pair", func(a *schedtest.Actor) {
		ok, x := double(a, 1)
		other, y := double(a, 3)
		a.Step("check")
		if (x == 4) != ok || (y == 8) != other || x < 2 || x > 4 || y < 6 || y > 8 {
			a.Fatal("wrong return")
		}
	})
}

func Ignored(s *schedtest.Scenario) {
	s.Go("pair", func(a *schedtest.Actor) {
		total := 0
		for i := range 2 {
			v, _ := split(a, i)
			total += v
		}
		split(a, 0)
		if total < 1 || total > 3 {
			a.Fatal("wrong sum")
		}
	})
}

func addressPair(a *schedtest.Actor, n *int) (int, *int) {
	a.Step("pointer")
	return *n, n
}

func PointerResult(s *schedtest.Scenario) {
	var n int
	s.Go("pointer", func(a *schedtest.Actor) {
		before, p := addressPair(a, &n)
		a.Step("returned")
		*p = before + 2
		// With shared-memory scheduling the writer can run here too.
		if got := n; got != before+2 && got != 1 {
			panic("lost shared cell")
		}
	})
	s.Go("writer", func(*schedtest.Actor) { n = 1 })
}

type branchBox struct {
	mu    sync.Mutex
	value int
}

func (b *branchBox) change(a *schedtest.Actor, n int) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	old := b.value
	if a.Choose("path", 2) == 0 {
		a.Step("add")
		b.value = old + n
		return old, true
	}
	a.Step("subtract")
	b.value = old - n
	return old, false
}

func BranchCalls(s *schedtest.Scenario) {
	var b branchBox
	s.Group("work", 2, func(a *schedtest.Actor) {
		n := a.Index() + 1
		old, add := b.change(a, n)
		a.Step("after")
		if old == 0 && add {
			a.Step("added first")
		}
	})
	s.Invariant(func() bool { return b.value >= -3 && b.value <= 3 })
}

func pick(a *schedtest.Actor, base int) int {
	n := base
	if a.Choose("left", 2) != 0 {
		n += 2
	}
	a.Step("commit")
	return n
}

func BranchLoop(s *schedtest.Scenario) {
	s.Go("sum", func(a *schedtest.Actor) {
		sum := 0
		for i := range 2 {
			sum += pick(a, i)
		}
		if sum != 1 && sum != 3 && sum != 5 {
			a.Fatal("wrong sum")
		}
	})
}

func repeat(a *schedtest.Actor, n int) int {
	for range 2 {
		n = pick(a, n)
	}
	return n
}

// A back edge inside a helper returns to the same invocation. The
// next call starts with new locals and can take different branches.
func NestedBranches(s *schedtest.Scenario) {
	s.Go("nested", func(a *schedtest.Actor) {
		left := repeat(a, 1)
		right := repeat(a, 10)
		if left > 5 || left < 1 || right < 10 || right > 14 {
			a.Fatal("wrong values")
		}
		if left+right == 15 {
			a.Step("middle")
		}
	})
}

func unbounded(a *schedtest.Actor, n int) int {
	for n > 0 {
		n += a.Choose("delta", 2)
	}
	return n
}

func UnboundedCall(s *schedtest.Scenario) {
	s.Go("spin", func(a *schedtest.Actor) { unbounded(a, 1) })
}

func LargeCall(s *schedtest.Scenario) {
	s.Go("budget", func(a *schedtest.Actor) {
		for range 100000 {
			repeat(a, 1)
		}
	})
}

func conditional(b *branchBox, a *schedtest.Actor) (value int) {
	b.mu.Lock()
	if a.Choose("release", 2) == 1 {
		defer b.mu.Unlock()
	}
	return b.value
}

func ConditionalDefer(s *schedtest.Scenario) {
	var b branchBox
	s.Go("caller", func(a *schedtest.Actor) { conditional(&b, a) })
}

func FramedCalls(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		original := a.Choose("input", 2)
		first := pick(a, 1)
		second := pick(a, 3)
		a.Step("inspect")
		if first < 1 || first > 3 || second < 3 || second > 5 {
			panic("wrong return")
		}
		if original == 1 {
			a.Step("one")
		}
	})
}

func maybeFault(a *schedtest.Actor, v int) int {
	a.Step("before fault")
	if v == 1 {
		panic("fault in callee")
	}
	return v + 3
}

func FramedFault(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		v := a.Choose("input", 2)
		result := maybeFault(a, v)
		if result != v+3 {
			panic("wrong result")
		}
	})
}

// Group entry labels start at zero even after another registration.
// The actor index passed through the helper is scenario-wide.
func ActorEntries(s *schedtest.Scenario) {
	s.Go("", func(*schedtest.Actor) {})
	s.Group("work", 2, func(a *schedtest.Actor) {
		id := a.Index()
		checkIndex(a, id)
	})
}
func checkIndex(a *schedtest.Actor, id int) {
	if id == 1 {
		a.Step("left")
	} else if id == 2 {
		a.Step("right")
	} else {
		panic("group index")
	}
	if id != a.Index() {
		panic("changed actor")
	}
}

func storeOutput[T ~int](a *schedtest.Actor, p *T) {
	*p = 7
	a.Step("stored")
}

func localOutput(a *schedtest.Actor) {
	var x int
	if x != 0 {
		panic("stale output")
	}
	storeOutput(a, &x)
	if x != 7 {
		panic("lost output")
	}
}

func LocalOutput(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) { localOutput(a) })
}

func RepeatedOutput(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		for range 2 {
			localOutput(a)
		}
	})
}
