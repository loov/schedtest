package rwmutex

import (
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Initial
	var events []st.Event
	for _, id := range []int{0, 0, 2, 2, 0, 0, 0, 2, 2, 2} {
		label, n := m.Offer(s, id)
		if n != 1 {
			t.Fatal(id, label, n, events)
		}
		c := st.Choice{Actor: id, Label: label}
		events = append(events, st.Event{Step: len(events) + 1, Choice: c})
		s = m.Resume(s, c)
	}
	m.History(events)
	// The first attempt merely announces the writer. Only the
	// second one acquires the lock after the reader exits.
	for i, want := range map[int]string{2: "rlock W0", 7: "runlock W0", 8: "lock W0", 10: "unlock W0"} {
		if !slices.Contains(events[i-1].Sync, want) {
			t.Fatal(i, want, events)
		}
	}
	if len(events[3].Sync) != 0 || !slices.Contains(events[7].Causes, 7) {
		t.Fatal(events)
	}
}
