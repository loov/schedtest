package indexmem

import "github.com/loov/schedtest"

func bump[T ~int](p *T) { *p++ }
func Chosen(s *schedtest.Scenario) {
	data := []int{0, 0}
	tail := data[1:]
	s.Go("left", func(a *schedtest.Actor) {
		i := a.Choose("index", 2)
		bump(&data[i])
	})
	s.Go("right", func(*schedtest.Actor) { tail[0]++ })
	s.Invariant(func() bool { return data[0]+data[1] <= 2 })
}
func Changed(s *schedtest.Scenario) {
	var data [2]int
	var i int
	s.Go("left", func(*schedtest.Actor) { bump(&data[i]) })
	s.Go("right", func(*schedtest.Actor) { i = 1; data[0]++ })
	s.Invariant(func() bool { return data[0]+data[1] <= 2 })
}

// A store through the old header must keep targeting the old array.
func Replace(s *schedtest.Scenario) {
	old := []int{0, 0}
	current := old[1:]
	next := []int{0}
	s.Go("left", func(*schedtest.Actor) { bump(&current[0]) })
	s.Go("right", func(*schedtest.Actor) { current = next; old[1]++ })
	s.Invariant(func() bool { return old[1]+next[0] <= 2 })
}

func Shift(s *schedtest.Scenario) {
	data := []int{0, 0}
	current := data
	s.Go("left", func(*schedtest.Actor) { current[0]++ })
	s.Go("right", func(*schedtest.Actor) { current = tail(current); data[1]++ })
	s.Invariant(func() bool { return data[0]+data[1] <= 2 })
}

func tail[T any](items []T) []T { return items[1:] }
func selectPart(a *schedtest.Actor, first, second []int, which int) ([]int, int) {
	if which == 0 {
		return tail(first), 1
	}
	view := tail(second)
	a.Step("hold")
	return view, 2
}

// The descriptor and scalar tuple result must both survive the pause.
func Returned(s *schedtest.Scenario) {
	first := []int{1, 2}
	second := []int{3, 4}
	s.Go("left", func(a *schedtest.Actor) {
		i := a.Choose("index", 2)
		view, add := selectPart(a, first, second, i)
		a.Step("use")
		view[0] += add
	})
	s.Go("right", func(*schedtest.Actor) { second[1]++ })
	s.Invariant(func() bool { return first[0] == 1 && second[0] == 3 && first[1] <= 3 && second[1] <= 7 })
}

// Both descriptors keep the original capacity limit. The earlier
// view must still read the second element after the header moves.
func HeaderBounds(s *schedtest.Scenario) {
	current := []int{1, 2, 3}[:2]
	s.Go("writer", func(a *schedtest.Actor) {
		current = current[1:]
		saved := current
		current = current[1:]
		n := a.Choose("index", 4)
		if len(saved) != 1 || cap(saved) != 2 || len(current) != 0 || cap(current) != 1 || saved[0] != 2 {
			panic("lost slice header")
		}
		if n == 3 {
			_ = current[1:]
			return
		}
		saved[n-1]++
	})
}

// An invariant may run before and after the assignment. Proving the
// index against just one backing would read a different cell.
func ShortInitial(s *schedtest.Scenario) {
	view := []int{1}
	s.Go("writer", func(*schedtest.Actor) { view = []int{1, 2} })
	s.Invariant(func() bool { return view[1] == 2 })
}

func ShortPublication(s *schedtest.Scenario) {
	view := []int{1, 2}
	s.Go("writer", func(*schedtest.Actor) { view = []int{1} })
	s.Invariant(func() bool { return view[1] == 2 })
}

// A three-index slice can extend beyond len. The most restrictive
// bound wins when more than one index is out of range.
func RangeBounds(s *schedtest.Scenario) {
	current := []int{1, 2, 3}[:1]
	s.Go("writer", func(a *schedtest.Actor) {
		n := a.Choose("bound", 6) - 2
		current = current[1 : n : n+1]
		a.Step("use")
		if len(current) != n-1 || cap(current) != n || current[:n][0] != 2 {
			panic("lost slice bounds")
		}
	})
}

func UnsignedBound(s *schedtest.Scenario) {
	var data [2]int
	s.Go("writer", func(a *schedtest.Actor) {
		end := uint64(a.Choose("end", 2) - 1)
		view := data[:end]
		a.Step("use")
		if len(view) != 0 || cap(view) != 2 {
			panic("lost array bounds")
		}
	})
}

func MakeBounds(s *schedtest.Scenario) {
	s.Go("allocate", func(a *schedtest.Actor) {
		n := a.Choose("length", 4) - 1
		v := make([]int, n, 1)
		a.Step("check")
		if len(v) != n || cap(v) != 1 {
			panic("lost allocation bounds")
		}
	})
}

// A replacement invalidates the append site's capacity bound.
func ReplaceBeforeAppend(s *schedtest.Scenario) {
	view := []int{1}
	other := []int{1, 2, 3, 4}
	s.Go("grow", func(a *schedtest.Actor) {
		if a.Choose("base", 2) != 0 {
			view = other
		}
		view = append(view, 5)
	})
}

// The second result never flows back into the captured header.
func DetachedAppend(s *schedtest.Scenario) {
	view := []int{1}
	s.Go("grow", func(a *schedtest.Actor) {
		view = append(view, 2)
		extra := append(view, 3, 4, 5)
		a.Step("saved")
		if extra[4] != 5 {
			panic("lost detached view")
		}
	})
}

// Both bounds depend on the same variable but leave only one element.
func ShortDynamicView(s *schedtest.Scenario) {
	var data [4]int
	view := data[:2]
	s.Go("move", func(a *schedtest.Actor) {
		i := a.Choose("base", 2)
		view = data[i+1 : i+2]
	})
	s.Invariant(func() bool { return view[1] == 0 })
}

func ClearSharedPointer(s *schedtest.Scenario) {
	var data [2]int
	p := &data[0]
	s.Go("move", func(*schedtest.Actor) { p = &data[1] })
	s.Go("clear", func(*schedtest.Actor) { p = nil })
	s.Invariant(func() bool { return *p == 0 })
}
