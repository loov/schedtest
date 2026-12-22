package schedtest

import (
	"go/token"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// TestLaneWaitAddress checks that the lane key maps a mutex in the actor's
// own slot, and names the other lane for a mutex in its slot, whose address
// does not move with the lanes.
func TestLaneWaitAddress(t *testing.T) {
	wait := func(index int, addr int64) (int64, laneSet) {
		l := &lanes{n: 2, columns: []object{{base: 10, size: 2}}, captures: make([]int64, 2)}
		l.all = 3
		l.names = make([]laneSet, 14)
		l.names[10], l.names[11], l.names[12], l.names[13] = 1, 1, 2, 2
		s := &image{program: &program{indexed: l}, actors: make([]thread, 2)}
		s.actors[index].mutex = addr
		key, pins := s.laneActor(index)
		return key.mutex, pins
	}
	first, pins := wait(0, 11)
	if second, other := wait(1, 13); first != second || first == 11 || pins|other != 0 {
		t.Fatal(first, second, pins, other)
	}
	if got, pins := wait(0, 5); got != 5 || pins != 0 {
		t.Fatal(got, pins)
	}
	if got, pins := wait(0, 12); got != 12 || pins != 2 {
		t.Fatal(got, pins)
	}
}

// TestLaneSuspends checks that the scan takes a modeled call for a part of a
// step only if the interpreter runs it without a scheduling point.
func TestLaneSuspends(t *testing.T) {
	c := &laneScan{image: &image{program: &program{}}}
	inside := 0
	for name, flags := range intrinsics {
		if !c.suspends(&ssa.Call{}, name) {
			if inside++; flags&invisible == 0 || flags&(gapBefore|gapCount) != 0 {
				t.Errorf("the scan lets no other actor run at %s", name)
			}
		}
	}
	if !c.suspends(&ssa.Go{}, "") {
		t.Error("the scan lets no other actor run at a go statement")
	}
	// With SharedMemory the interpreter stops at whatever touches the heap.
	shared := &laneScan{image: &image{program: &program{analysis: analysis{sharedMemory: true}}}}
	for _, ins := range []ssa.Instruction{&ssa.Store{}, &ssa.UnOp{Op: token.MUL}, &ssa.MapUpdate{}, &ssa.Next{}} {
		if c.suspends(ins, "") || !shared.suspends(ins, "") {
			t.Errorf("%T: a step can end there only with SharedMemory", ins)
		}
	}
	if inside == 0 {
		t.Error("the scan suspends at every call")
	}
}
