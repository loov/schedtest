package loops

import (
	"testing"

	st "github.com/loov/schedtest"
)

// The next iteration needs pick even though nothing uses it between
// the pause and the back edge. Its final use precedes the last pause.
func branch(s *st.Scenario) {
	s.Go("branch", func(a *st.Actor) {
		pick := a.Choose("pick", 3)
		x, y := 1, 2
		for i := 0; i < 3; i++ {
			if pick == i {
				a.Step("hit")
			} else {
				a.Step("miss")
			}
			x, y = y, x
		}
		if x != 2 || y != 1 {
			panic("swap")
		}
	})
}

// Resuming a pause can reach the shared update through a back edge.
// A reduction needs to see that access on both iterations.
func updates(s *st.Scenario) {
	var n int
	s.Group("add", 2, func(a *st.Actor) {
		for range 2 {
			n++
			a.Step("again")
		}
	})
	s.Go("clear", func(a *st.Actor) { n = 0 })
}

func TestUpdatesShared(t *testing.T) {
	m, err := (st.ModelConfig{SharedMemory: true}).Compile(updates)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
		got, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
		if err != nil || !got.Complete {
			t.Fatal(r, got, err)
		}
	}
}

func unlimited(s *st.Scenario) {
	s.Go("loop", func(a *st.Actor) {
		for {
			a.Step("forever")
		}
	})
}
func descending(s *st.Scenario) {
	s.Go("loop", func(a *st.Actor) {
		for i := 0; i < 3; i-- {
			a.Step("again")
		}
	})
}
func overBudget(s *st.Scenario) {
	s.Go("loop", func(a *st.Actor) {
		for range 2048 {
			for range 2048 {
				a.Step("again")
			}
		}
	})
}
func skipIncrement(s *st.Scenario) {
	s.Go("loop", func(a *st.Actor) {
		for i := 0; i < 2; {
			if a.Step("again") {
				continue
			}
			i++
		}
	})
}
func skipTest(s *st.Scenario) {
	s.Go("loop", func(a *st.Actor) {
		for i := 0; i < 2 || a.Step("again"); i++ {
		}
	})
}
func changing(s *st.Scenario) {
	data := []int{1, 2}
	s.Go("loop", func(a *st.Actor) {
		for range data {
			a.Step("again")
		}
	})
	s.Go("resize", func(*st.Actor) { data = data[:1] })
}
func allocating(s *st.Scenario) {
	s.Go("loop", func(a *st.Actor) {
		for i := 0; i < 2; i++ {
			data := []int{i}
			a.Step("again")
			if data[0] != i {
				panic("data")
			}
		}
	})
}
func wrapping(s *st.Scenario) {
	s.Go("loop", func(a *st.Actor) {
		for i := uint8(0); i <= 255; i++ {
			a.Step("again")
		}
	})
}

func growingText(s *st.Scenario) {
	s.Go("loop", func(a *st.Actor) {
		text := "a"
		for range 50 {
			text += text
		}
		if text == "" {
			panic("empty")
		}
	})
}
