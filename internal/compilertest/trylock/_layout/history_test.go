package trylock

import (
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func TestTryLockHistory(t *testing.T) {
	m := shared_TryShared_machineSSA()
	check := func(actors []int, want ...string) {
		t.Helper()
		s := m.Initial
		var events []st.Event
		for i, actor := range actors {
			label, n := m.Offer(s, actor)
			if n != 1 {
				t.Fatal(i, label, n)
			}
			c := st.Choice{Actor: actor, Label: label}
			events = append(events, st.Event{Step: i + 1, Choice: c})
			s = m.Resume(s, c)
		}
		m.History(events)
		var got []string
		for _, event := range events {
			got = append(got, event.Sync...)
		}
		if !slices.Equal(got, want) {
			t.Fatal(events)
		}
	}

	// Reserving the writer mutex does not acquire the write lock.
	check([]int{0, 0})
	// A reader can enter while the reservation is outstanding.
	check([]int{0, 0, 1, 1}, "rlock W0")
	// The writer owns the lock. Both attempts fail.
	check([]int{0, 0, 0, 1, 1, 1}, "lock W0")
	// With the writer gone, the second attempt takes the lock.
	check([]int{0, 0, 0, 1, 1, 0, 0, 0, 0, 1, 1}, "lock W0", "read word[0]", "write word[0]", "unlock W0", "lock W0")
}
