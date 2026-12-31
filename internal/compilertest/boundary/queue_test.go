package boundary

import (
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

type message struct {
	current []int
	p       *int
	read    func() int
}

func second[T any](a *schedtest.Actor, xs []T) *T {
	p := &xs[1]
	a.Step("pointer")
	return p
}

func enqueue(a *schedtest.Actor, ch chan<- message) {
	ch <- message{current: []int{0, 0}}
	xs := []int{1, 7}
	view := xs[1:]
	p := second(a, xs)
	ch <- message{xs, p, func() int { return view[0] }}
}

func queuedPointer(s *schedtest.Scenario) {
	ch := make(chan message, 2)
	s.Go("queue", func(a *schedtest.Actor) {
		enqueue(a, ch)
		// Drop the first array. Only the second queued message now
		// roots the live array, its interior pointer and the closure.
		<-ch
		a.Step("queued")
		grow := a.Choose("append", 2)
		msg := <-ch
		if msg.p != &msg.current[1] || *msg.p != 7 || msg.read() != 7 {
			panic("queue lost an alias")
		}
		if grow != 0 {
			msg.current = append(msg.current, 3)
		}
		*msg.p = 9
		a.Step("updated")
		if msg.read() != 9 || msg.current[1] != 9-2*grow {
			panic("write followed the wrong backing array")
		}
	})
}

// Replay the two suffixes in both orders from the same immutable queue.
func queuePaths(t *testing.T, cfg schedtest.ModelConfig) [][]schedtest.Choice {
	t.Helper()
	m, err := cfg.Compile(queuedPointer)
	if err != nil {
		t.Fatal(err)
	}
	state := m.Initial
	var path []schedtest.Choice
	step := func(label string, variant int) {
		t.Helper()
		c := schedtest.Choice{Label: label, Variant: variant}
		path = append(path, c)
		state = m.Resume(state, c)
		if err := m.Check(state); err != nil {
			t.Fatal(path, err)
		}
	}
	advance := func(want int) {
		t.Helper()
		for {
			label, n := m.Offer(state, 0)
			if n == want {
				return
			}
			if n != 1 || len(path) >= 128 {
				t.Fatal("unexpected offer", path, label, n)
			}
			step(label, 0)
		}
	}
	advance(2)
	saved, prefix := state, len(path)
	paths := make([][]schedtest.Choice, 2)
	for _, grow := range []int{0, 1, 1, 0} {
		state, path = saved, path[:prefix]
		label, n := m.Offer(state, 0)
		if n != 2 {
			t.Fatal("lost append choice", n)
		}
		step(label, grow)
		advance(0)
		if err := m.Terminal(state); err != nil {
			t.Fatal(path, err)
		}
		if prev := paths[grow]; prev != nil && !slices.Equal(path, prev) {
			t.Fatal("replay changed", path, prev)
		}
		paths[grow] = slices.Clone(path)
	}
	return paths
}
