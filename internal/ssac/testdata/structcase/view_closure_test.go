package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func viewCallbacks[T ~int](view []T, p *T) (func() T, func(T)) {
	read := func() T {
		get := func() T { return view[0] }
		return get()
	}
	return read, func(v T) { *p = v }
}

// Growing current must leave both closures bound to the old array,
// even when another writer's publication has moved it.
func ViewCallbacks(s *st.Scenario) {
	data := []int{1, 7}
	s.Group("writer", 2, func(a *st.Actor) {
		current := []int{1 + a.Index(), 7}
		data = current
		view := current[1:]
		p := pausedElement(a, current)
		read, write := viewCallbacks(view, p)
		grow := a.Choose("append", 2)
		if current[1] != 7 || read() != 7 {
			panic("branch restore changed the view")
		}
		if grow != 0 {
			current = append(current, 3)
		}
		write(9)
		a.Step("updated")
		if read() != 9 || current[1] != 9-2*grow {
			panic("closure lost the original array")
		}
	})
	s.Invariant(func() bool { return data[0] > 0 })
}

func replaceView(view []int) func() int {
	return func() int {
		view = view[1:]
		return view[0]
	}
}

func ReplaceView(s *st.Scenario) {
	s.Go("caller", func(a *st.Actor) {
		read := replaceView([]int{1, 2, 3})
		first := read()
		a.Step("moved")
		if read() != first+1 {
			panic("lost reassignment")
		}
	})
}

func redirect(p, q *int) func() {
	return func() {
		move := func() { p = q }
		move()
		*p = 9
	}
}

func RedirectPointer(s *st.Scenario) {
	s.Go("caller", func(a *st.Actor) {
		data := []int{1, 7}
		write := redirect(&data[0], &data[1])
		a.Step("held")
		write()
		if data[0] != 1 || data[1] != 9 {
			panic("ignored pointer reassignment")
		}
	})
}

func TestViewCallbacks(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		st.Check(t, ViewCallbacks, st.Options{Compact: true, Audit: true})
		m, err := st.Compile(ViewCallbacks)
		if err != nil {
			t.Fatal(err)
		}
		step := func(s st.ModelState, id, variant int) st.ModelState {
			t.Helper()
			label, count := m.Offer(s, id)
			if variant >= count {
				t.Fatal(id, label, count)
			}
			next := m.Resume(s, st.Choice{Actor: id, Label: label, Variant: variant})
			if err := m.Check(next); err != nil {
				t.Fatal(err)
			}
			return next
		}
		for first := range 2 {
			// Pause both helpers, then obtain the first writer's
			// closures after relocation. Restore the choice each time.
			held := step(m.Initial, first, 0)
			both := step(held, 1-first, 0)
			choice := step(both, first, 0)
			var updated [2]st.ModelState
			for i, grow := range []int{0, 1, 1, 0} {
				s := step(choice, first, grow)
				if i >= 2 && s != updated[grow] {
					t.Fatal("replay changed the updated state", first, grow)
				}
				updated[grow] = s
				step(s, first, 0)
			}
		}
	})
}
