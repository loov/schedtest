package schedtest

import (
	"slices"
	"testing"
)

func TestWakeCauses(t *testing.T) {
	h := newEventHistory()
	// Actor 0 waits in Cond.Wait. Before its Locker.Unlock returns it
	// receives a signal and then a channel handoff.
	for i, id := range []int{0, 1, 2} {
		h.begin(&Event{Step: i + 1, Choice: Choice{Actor: id}})
		if id != 0 {
			h.resume(0, 1)
		}
	}
	e := Event{Step: 4, Choice: Choice{Actor: 0}}
	h.begin(&e)
	if !slices.Equal(e.Causes, []int{1, 2, 3}) {
		t.Errorf("wake causes %v", e.Causes)
	}
	e.Step++
	h.begin(&e)
	if !slices.Equal(e.Causes, []int{4}) {
		t.Errorf("stale causes %v", e.Causes)
	}
}
