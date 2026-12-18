package schedtest

import "testing"

// TestLaneWaitAddress checks that the lane key maps a mutex in the actor's
// own slot and rejects one in another lane's slot, which the key would
// otherwise keep as an absolute address that does not move with the lane.
func TestLaneWaitAddress(t *testing.T) {
	l := &lanes{n: 2, columns: []object{{base: 10, size: 2}}}
	if got := l.waitAddress(13, 1); got != 11 {
		t.Fatal(got)
	}
	if got := l.waitAddress(5, 0); got != 5 {
		t.Fatal(got)
	}
	defer func() {
		if _, ok := recover().(laneError); !ok {
			t.Fatal("no lane error")
		}
	}()
	l.waitAddress(12, 0)
}
