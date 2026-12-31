package structcase

import (
	"testing"

	"github.com/loov/schedtest"
)

// The closures and their caller share the original backing even when
// the append moves current to a new one. The second actor can replace
// the last shared reference to that backing while the first is paused.
func LocalClosures(s *schedtest.Scenario) {
	published := []int{1, 7}
	s.Group("writer", 2, func(a *schedtest.Actor) {
		current := []int{1 + a.Index(), 7}
		view := current[1:]
		p := pausedElement(a, current)
		published = view
		read := func(delta int) int {
			get := func() int { return view[0] }
			return get() + delta
		}
		write := func(v int) int {
			*p = v
			a.Step("updated")
			return *p
		}
		grow := a.Choose("append", 2)
		if grow != 0 {
			current = append(current, 3)
		}
		if forwardInt(read, 1) != 8 || forwardInt(write, 9) != 9 {
			panic("lost closure binding")
		}
		if read(0) != 9 || current[1] != 9-2*grow {
			panic("lost original backing")
		}
	})
	s.Invariant(func() bool { return published[0] > 0 })
}

// Both closures use p on each iteration. Only the element changes.
func RepeatedLocalClosures(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		var data [2]int
		view := data[:]
		index := a.Choose("slot", 2)
		p := &view[index]
		add := func(n int) int { *p += n; return *p }
		sum := func(i int) int { return view[i] + *p }
		alias := add
		for i := range 2 {
			if forwardInt(alias, 1) != i+1 {
				panic("stale pointer")
			}
			a.Step("updated")
			if sum(index) != 2*(i+1) || *p != i+1 || view[1-index] != 0 {
				panic("wrong index")
			}
		}
	})
}

func LateLocalPointer(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		var p *int
		read := func() int { return *p }
		data := []int{1}
		p = &data[0]
		a.Step("assigned")
		_ = read()
	})
}

func ReplaceLocalView(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		view := []int{1, 2}
		get := func() int { return view[0] }
		view = view[1:]
		a.Step("moved")
		if get() != 2 {
			panic("ignored replacement")
		}
	})
}

func RedirectLocalPointer(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		data := []int{1, 2}
		p := &data[0]
		redirect := func() {
			move := func() { p = &data[1] }
			move()
		}
		redirect()
		a.Step("moved")
		if *p != 2 {
			panic("ignored replacement")
		}
	})
}

func TestLocalClosures(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		schedtest.Check(t, LocalClosures, schedtest.Options{Compact: true, Audit: true})
		schedtest.Check(t, RepeatedLocalClosures, schedtest.Options{Compact: true, Audit: true})
	})
}

func TestLocalClosuresShared(t *testing.T) {
	m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(LocalClosures)
	if err != nil {
		t.Fatal(err)
	}
	run := func(verify bool) {
		t.Helper()
		for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
			if got, err := m.Explore(schedtest.Options{Reduction: r, Verify: verify && r != schedtest.ReductionNone}); err != nil || !got.Complete {
				t.Fatal(r, got, err)
			}
		}
	}
	// Shared memory adds a scheduling point at each access. Merge the
	// full graph, then verify every interleaving of both writers' reads
	// after each pair of append decisions.
	run(false)
	start := m.Initial
	for mask := range 4 {
		m.Initial = start
		for id := range m.Actors {
			for {
				label, n := m.Offer(m.Initial, id)
				if label == "updated" && n == 1 {
					break
				}
				c := schedtest.Choice{Actor: id, Label: label}
				if label == "append" && n == 2 {
					c.Variant = (mask >> id) & 1
				} else if n != 1 {
					t.Fatal(id, label, n)
				}
				m.Initial = m.Resume(m.Initial, c)
			}
		}
		run(true)
	}
}
