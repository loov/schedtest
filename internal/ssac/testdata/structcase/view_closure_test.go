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
		fixed, err := st.Compile(ViewCallbacks)
		if err != nil {
			t.Fatal(err)
		}
		// An explicit step budget selects managed frames. Keep the
		// limit above every branch so it cannot change the graph.
		managed, err := (st.ModelConfig{MaxInstructions: 10000}).Compile(ViewCallbacks)
		if err != nil {
			t.Fatal(err)
		}
		compareViews(t, fixed, managed)
		replayViews(t, fixed)
		replayViews(t, managed)
	})
}

// Compare both directions of the state mapping. A lost merge and an
// extra merge could otherwise cancel in the total state count.
func compareViews(t *testing.T, fixed, managed st.Machine[st.ModelState]) {
	t.Helper()
	if fixed.Actors != 2 || managed.Actors != 2 {
		t.Fatal(fixed.Actors, managed.Actors)
	}
	forward := map[st.ModelState]st.ModelState{}
	reverse := map[st.ModelState]st.ModelState{}
	leaves := 0
	var walk func(st.ModelState, st.ModelState)
	walk = func(x, y st.ModelState) {
		if prev, ok := forward[x]; ok && prev != y {
			t.Fatal("managed frames lost a merge", x, prev, y)
		}
		if prev, ok := reverse[y]; ok && prev != x {
			t.Fatal("managed frames added a merge", y, prev, x)
		}
		forward[x], reverse[y] = y, x
		if fixed.Check(x) != nil || managed.Check(y) != nil {
			t.Fatal("view invariant", x, y)
		}
		leaf := true
		for id := range 2 {
			a, n := fixed.Offer(x, id)
			b, m := managed.Offer(y, id)
			if fixed.Unstarted(x, id) != managed.Unstarted(y, id) || n != m || n != 0 && a != b {
				t.Fatal(x, y, id, a, n, b, m)
			}
			for v := range n {
				leaf = false
				walk(fixed.Resume(x, st.Choice{Actor: id, Label: a, Variant: v}),
					managed.Resume(y, st.Choice{Actor: id, Label: b, Variant: v}))
			}
		}
		if leaf {
			if fixed.Terminal != nil && fixed.Terminal(x) != nil || managed.Terminal(y) != nil {
				t.Fatal("unexpected deadlock", x, y)
			}
			leaves++
		}
	}
	// Only the typed ID table charges a constant number of bytes
	// per snapshot. Detect accidentally testing the same layout twice.
	perState := fixed.StorageBytes()
	walk(fixed.Initial, managed.Initial)
	want := perState * int64(len(forward))
	if fixed.StorageBytes() != want || managed.StorageBytes() == want {
		t.Fatal("snapshot storage", fixed.StorageBytes(), managed.StorageBytes(), want)
	}
	// The walk counts the initial snapshot and the 60 reached by transitions.
	if len(forward) != 61 || leaves != 280 {
		t.Fatal(len(forward), leaves)
	}
}

func replayViews(t *testing.T, m st.Machine[st.ModelState]) {
	t.Helper()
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
}
