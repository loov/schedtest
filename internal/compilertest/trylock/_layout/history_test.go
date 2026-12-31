package trylock

import (
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestTryLockHistory(t *testing.T) {
	m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(TryShared)
	if err != nil {
		t.Fatal(err)
	}
	check := func(actors []int, want ...string) {
		t.Helper()
		s := m.Initial
		var events []schedtest.Event
		for i, actor := range actors {
			label, n := m.Offer(s, actor)
			if n != 1 {
				t.Fatal(i, label, n)
			}
			c := schedtest.Choice{Actor: actor, Label: label}
			events = append(events, schedtest.Event{Step: i + 1, Choice: c})
			s = m.Resume(s, c)
		}
		schedtest.ReplayFixtureHistory(m, events)
		var got []string
		for _, event := range events {
			for _, note := range event.Sync {
				name, _, _ := strings.Cut(note, "@")
				got = append(got, name)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatal(events)
		}
	}

	// Reserving the writer mutex does not acquire the write lock.
	check([]int{0, 0})
	// A reader can enter while the reservation is outstanding.
	check([]int{0, 0, 1, 1}, "rlock rw")
	// The writer owns the lock. Both attempts fail.
	check([]int{0, 0, 0, 1, 1, 1}, "lock rw")
	// With the writer gone, the second attempt takes the lock.
	check([]int{0, 0, 0, 1, 1, 0, 0, 0, 0, 1, 1}, "lock rw", "read n", "write n", "unlock rw", "lock rw")
}
