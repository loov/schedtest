package structcase

import st "github.com/loov/schedtest"

func adjust[T ~int](a *st.Actor, p, q *T) {
	old := *p
	*q += 2
	a.Step("adjust")
	*p += old
}

func forwardAdjust(a *st.Actor, p *int) { adjust(a, p, p) }

// Both arguments must keep the original backing even though the
// caller makes a different choice on each trip.
func ElementArg(s *st.Scenario) {
	data := []int{1, 2}
	s.Go("actor", func(a *st.Actor) {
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

func ArrayArg(s *st.Scenario) {
	var data [2]int
	s.Go("actor", func(a *st.Actor) {
		i := a.Choose("slot", 2)
		incrementSlot(&data[i])
		if data[i] != 1 {
			panic("wrong index")
		}
	})
}

func reveal(p *int) *int { return p }

func EscapeElementArg(s *st.Scenario) {
	data := []int{1, 2}
	s.Go("actor", func(*st.Actor) { *reveal(&data[0])++ })
}

// An append between argument evaluation and the helper's store
// replaces the slice backing. Both aliases must still update the
// element chosen at entry, even after resuming from another snapshot.
func RebindElement(s *st.Scenario) {
	data := []int{1}
	original := data
	s.Go("actor", func(a *st.Actor) {
		p := &data[0]
		forwardAdjust(a, p)
		if *p != 4 {
			panic("stale address")
		}
	})
	s.Go("grow", func(*st.Actor) { data = append(data, 9) })
	// If the helper writes the original array, the copy can lag
	// behind it. SharedMemory can copy even before the first write.
	s.Invariant(func() bool { return original[0] == 1 || data[0] <= original[0] })
}
