package structcase

import (
	"sync"

	"github.com/loov/schedtest"
)

func adjust[T ~int](a *schedtest.Actor, p, q *T) {
	old := *p
	*q += 2
	a.Step("adjust")
	*p += old
}

func forwardAdjust(a *schedtest.Actor, p *int) { adjust(a, p, p) }

// Both arguments must keep the original backing even though the
// caller makes a different choice on each trip.
func ElementArg(s *schedtest.Scenario) {
	data := []int{1, 2}
	s.Go("actor", func(a *schedtest.Actor) {
		for range 2 {
			i := a.Choose("slot", 2)
			p := &data[i]
			old := *p
			forwardAdjust(a, p)
			if data[i] != 2*old+2 {
				panic("wrong slot")
			}
		}
	})
}

func incrementSlot(p *int) { *p++ }

func ArrayArg(s *schedtest.Scenario) {
	var data [2]int
	s.Go("actor", func(a *schedtest.Actor) {
		i := a.Choose("slot", 2)
		incrementSlot(&data[i])
		if data[i] != 1 {
			panic("wrong index")
		}
	})
}

func reveal(p *int) *int { return p }

func EscapeElementArg(s *schedtest.Scenario) {
	data := []int{1, 2}
	s.Go("actor", func(*schedtest.Actor) { *reveal(&data[0])++ })
}

// An append between argument evaluation and the helper's store
// replaces the slice backing. Both aliases must still update the
// element chosen at entry, even after resuming from another snapshot.
func RebindElement(s *schedtest.Scenario) {
	data := []int{1}
	original := data
	s.Go("actor", func(a *schedtest.Actor) {
		p := &data[0]
		forwardAdjust(a, p)
		if *p != 4 {
			panic("stale address")
		}
	})
	s.Go("grow", func(*schedtest.Actor) { data = append(data, 9) })
	// If the helper writes the original array, the copy can lag
	// behind it. SharedMemory can copy even before the first write.
	s.Invariant(func() bool { return original[0] == 1 || data[0] <= original[0] })
}

func pausedElement[T ~int](a *schedtest.Actor, data []T) *T {
	p := &data[1]
	a.Step("held")
	return p
}

// A returned pointer and a retained subslice keep the same backing
// even when append moves the caller's slice to a different array.
func ReturnElement(s *schedtest.Scenario) {
	data := []int{1, 7}
	s.Go("caller", func(a *schedtest.Actor) {
		current := data
		view := current[1:]
		p := pausedElement(a, current)
		grow := a.Choose("append", 2)
		if grow != 0 {
			current = append(current, 3)
		}
		*p = 9
		if view[0] != 9 || current[1] != 9-2*grow {
			panic("returned pointer lost its backing")
		}
	})
}

func chooseElement(a *schedtest.Actor, x, y *int) (*int, int) {
	if a.Choose("array", 2) == 0 {
		return x, 0
	}
	return y, 1
}

func ReturnPair(s *schedtest.Scenario) {
	left, right := []int{1, 7}, []int{2}
	s.Go("caller", func(a *schedtest.Actor) {
		for range 2 {
			p, i := chooseElement(a, &left[1], &right[0])
			before := *p
			q := reveal(p)
			a.Step("selected")
			incrementSlot(q)
			if *p != before+1 || i == 0 && left[1] != *p || i == 1 && right[0] != *p {
				panic("wrong returned element")
			}
		}
	})
}

// Each actor publishes a new array at the same allocation site.
// Collection can move a previously published array while its only
// remaining owner is a suspended actor.
func ReturnMoved(s *schedtest.Scenario) {
	data := []int{1, 7}
	s.Group("caller", 2, func(a *schedtest.Actor) {
		saved := []int{2, a.Index() + 7}
		data = saved
		p := pausedElement(a, saved)
		a.Step("returned")
		if *p != a.Index()+7 {
			panic("wrong relocated array")
		}
		*p = 9
		if saved[1] != 9 {
			panic("alias lost during collection")
		}
	})
	s.Invariant(func() bool { return data[0] != 0 })
}

func ReturnClosure(s *schedtest.Scenario) {
	var values [2]int
	s.Go("caller", func(a *schedtest.Actor) {
		get := func(q *int) *int { return reveal(q) }
		p := get(&values[1])
		a.Step("write")
		*p++
		if values[1] != 1 {
			panic("wrong closure result")
		}
	})
}

func badResult(a *schedtest.Actor, p *int) *int {
	if a.Choose("nil", 2) == 1 {
		return nil
	}
	return p
}

func NilElementResult(s *schedtest.Scenario) {
	data := []int{1, 2}
	s.Go("actor", func(a *schedtest.Actor) { *badResult(a, &data[0])++ })
}

func checkedSlot(data []int, i int) *int {
	if i < 0 || i > 1 {
		return &data[0]
	}
	return &data[i]
}

// Inlining must keep even the untaken index expressions valid Go.
// The last index exceeds both the backing and the snapshot word.
func GuardedIndex(s *schedtest.Scenario) {
	data := []int{9, 5}
	s.Go("caller", func(a *schedtest.Actor) {
		left := checkedSlot(data, -1)
		right := checkedSlot(data, 1)
		wide := checkedSlot(data, 1000000)
		a.Step("held")
		*left++
		if *right != 5 || *wide != 10 {
			panic("invalid constant index")
		}
	})
}

func unsafeSlot[T ~int](a *schedtest.Actor, v []T, i int) *T {
	a.Step("index")
	return &v[i]
}

func BadSliceIndex(s *schedtest.Scenario) {
	data := []int{9}
	s.Go("caller", func(a *schedtest.Actor) {
		*unsafeSlot(a, data, a.Choose("slot", 2))++
	})
}

func BadArrayIndex(s *schedtest.Scenario) {
	var data [1]int
	s.Go("caller", func(a *schedtest.Actor) {
		i := -a.Choose("slot", 2)
		a.Step("index")
		data[i]++
	})
}

func BadUnsignedIndex(s *schedtest.Scenario) {
	var data [1]int
	s.Go("caller", func(a *schedtest.Actor) {
		i := uint64(-a.Choose("slot", 2))
		a.Step("index")
		p := &data[i]
		*p = 9
	})
}

// The saved view can have a smaller length than both its backing and
// its initial descriptor. The second branch must fault before the store.
func BadReboundIndex(s *schedtest.Scenario) {
	data := []int{9, 8}
	s.Go("caller", func(a *schedtest.Actor) {
		i := a.Choose("slot", 2)
		data = data[:1]
		a.Step("index")
		data[i]++
	})
}

func BadStride(s *schedtest.Scenario) {
	var data [2]int
	s.Go("caller", func(a *schedtest.Actor) {
		i := a.Choose("slot", 2)
		a.Step("index")
		data[i*2]++
	})
}

func DeferredIndex(s *schedtest.Scenario) {
	data := []int{9}
	var mu sync.Mutex
	s.Go("caller", func(a *schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		data[a.Choose("slot", 2)]++
	})
}

func BoundedIndex(s *schedtest.Scenario) {
	data := []int{9, 8}
	var mu sync.Mutex
	s.Go("caller", func(a *schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		i := a.Choose("slot", 2)
		data[i]++
		data[1-i]--
	})
}

type slot[T ~int] struct {
	n   T
	set bool
}

func mark[T ~int](a *schedtest.Actor, slots *[2]slot[T]) {
	i := a.Choose("slot", 2)
	p := &slots[i]
	n := &p.n
	a.Step("save")
	*n += 1
	p.set = true
}

func IndexedFields(s *schedtest.Scenario) {
	var slots [2]slot[int]
	slots[1].n = 10
	s.Go("mark", func(a *schedtest.Actor) { mark(a, &slots) })
	s.Invariant(func() bool {
		return (!slots[0].set || slots[0].n == 1) && (!slots[1].set || slots[1].n == 11)
	})
}

// Both registrations must keep the original account index. The second
// cleanup runs first and must leave the capture intact for the first.
func auditTwice(a *schedtest.Actor, slots *[2]slot[int], i int) {
	p := &slots[i]
	defer func() { p.n++ }()
	defer func() { p.set = true }()
	a.Step("hold")
}

func DeferredFields(s *schedtest.Scenario) {
	var slots [2]slot[int]
	s.Go("mark", func(a *schedtest.Actor) {
		i := a.Choose("slot", 2)
		auditTwice(a, &slots, i)
		if slots[i].n != 1 || !slots[i].set || slots[1-i].n != 0 {
			panic("wrong slot")
		}
	})
}

func (p *slot[T]) bump(a *schedtest.Actor) {
	p.n++
	a.Step("bump")
	p.set = true
}

func LocalRecords(s *schedtest.Scenario) {
	s.Go("mark", func(a *schedtest.Actor) {
		p := new(slot[int])
		p.bump(a)
		if !p.set || p.n != 1 {
			panic("wrong receiver")
		}
		for i := range 2 {
			var v slot[int]
			if v.n != 0 {
				panic("stale value")
			}
			v.n = i + 1
			a.Step("keep")
			if v.n != i+1 || v.set {
				panic("lost value")
			}
		}
	})
}

func elementAt[T ~int](a *schedtest.Actor, data []T, i int) *T {
	if i == 0 {
		return &data[0]
	}
	p := &data[i]
	a.Step("held")
	return p
}

func ElementResult(s *schedtest.Scenario) {
	data := []int{1, 2, 3}
	s.Go("caller", func(a *schedtest.Actor) {
		i := a.Choose("slot", 2)
		p := elementAt(a, data[1:], i)
		a.Step("returned")
		incrementSlot(p)
		if data[i+1] != i+3 || data[2-i] != 3-i {
			panic("wrong returned element")
		}
	})
}

func eitherElement(a *schedtest.Actor, x, y []int) *int {
	if a.Choose("slot", 2) == 0 {
		return &x[0]
	}
	return &y[0]
}

func DifferentBackings(s *schedtest.Scenario) {
	x, y := []int{1}, []int{2}
	s.Go("caller", func(a *schedtest.Actor) {
		*eitherElement(a, x, y) = 3
	})
}

func ElementView(s *schedtest.Scenario) {
	data := []int{1, 2, 3}
	s.Go("caller", func(a *schedtest.Actor) {
		i := a.Choose("slot", 2)
		view := data[1:][i : i+1 : i+1]
		a.Step("held")
		view[0]++
		if data[i+1] != i+3 {
			panic("lost slice offset")
		}
	})
}

func ViewBounds(s *schedtest.Scenario) {
	data := make([]int, 1, 2)
	s.Go("caller", func(a *schedtest.Actor) {
		i := a.Choose("slot", 5) - 2
		data[i : i+1 : i+1][0]++
	})
}

func ElementCopy(s *schedtest.Scenario) {
	data := []int{4, 5}
	s.Go("caller", func(a *schedtest.Actor) {
		i := a.Choose("slot", 2)
		x := struct {
			n int
			p *int
		}{i, &data[i]}
		y := x
		a.Step("held")
		*y.p++
		if data[y.n] != i+5 {
			panic("lost copied address")
		}
	})
}

func RebindCopy(s *schedtest.Scenario) {
	data := []int{4, 5}
	s.Go("caller", func(a *schedtest.Actor) {
		i := a.Choose("slot", 2)
		x := struct{ p *int }{&data[i]}
		y := x
		y.p = &data[1-i]
		*y.p++
	})
}

func PrivateSlots(s *schedtest.Scenario) {
	var slots [2]*int
	s.Group("caller", 2, func(a *schedtest.Actor) {
		slots[a.Index()] = new(int)
		alias := slots[a.Index()]
		incrementSlot(alias)
		a.Step("held")
		if *slots[a.Index()] != 1 {
			panic("lost private slot")
		}
	})
}

func SharedSlots(s *schedtest.Scenario) {
	var slots [2]*int
	s.Group("caller", 2, func(a *schedtest.Actor) {
		slots[a.Index()] = new(int)
		a.Step("held")
		*slots[1-a.Index()] = 42
	})
}

func changeAfterStep(a *schedtest.Actor, v []int) {
	a.Step("held")
	v[0]++
}

func ArraySites(s *schedtest.Scenario) {
	x, y := []int{1}, []int{2}
	s.Go("caller", func(a *schedtest.Actor) {
		changeAfterStep(a, x)
		changeAfterStep(a, y)
		changeAfterStep(a, x)
		if x[0] != 3 || y[0] != 3 {
			panic("wrong array")
		}
	})
}

func DistinctSlotTargets(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		var x, y int
		links := [2]*int{&x, &y}
		*links[a.Choose("pick", 2)]++
		if x+y != 1 {
			panic("lost write")
		}
	})
}
