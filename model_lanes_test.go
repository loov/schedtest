package schedtest

import "testing"

// TestLaneWaitAddress checks that the lane key maps a mutex in the actor's
// own slot and rejects one in another lane's slot, which the key would
// otherwise keep as an absolute address that does not move with the lane.
func TestLaneWaitAddress(t *testing.T) {
	wait := func(index int, addr int64) int64 {
		l := &lanes{n: 2, columns: []object{{base: 10, size: 2}}}
		s := &image{program: &program{indexed: l}, actors: make([]thread, 2)}
		s.actors[index].mutex = addr
		return s.laneActor(index).mutex
	}
	if got := wait(1, 13); got != 11 {
		t.Fatal(got)
	}
	if got := wait(0, 5); got != 5 {
		t.Fatal(got)
	}
	defer func() {
		if _, ok := recover().(laneError); !ok {
			t.Fatal("no lane error")
		}
	}()
	wait(0, 12)
}
