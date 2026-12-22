package schedtest

import (
	"fmt"
	"go/token"
	"runtime"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/ssa"

	"github.com/loov/schedtest/internal/symcheck"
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

// TestTotal checks that the scan knows which of the calls that only compute a
// value can panic.
func TestTotal(t *testing.T) {
	var v Executor
	v.image = &image{program: &program{tuples: map[string]int64{}, strings: map[string]int64{}}}
	args := []int64{v.program.str(""), v.program.str("a"), -1 << 63, -1, 0, 1, 1<<63 - 1}
	try := func(call func()) (failed bool) {
		defer func() {
			switch e := recover().(type) {
			case limitation, libraryPanic:
				failed = true
			case runtime.Error:
				// A text that does not exist is no argument of a program.
				failed = !strings.Contains(e.Error(), "index out of range")
			}
		}()
		call()
		return false
	}
	found := 0
	check := func(name string, call func(a [4]int64)) {
		for _, x := range args {
			for _, y := range args {
				for _, z := range args {
					a := [4]int64{x, y, z, y}
					if try(func() { call(a) }) {
						if found++; total(name) {
							t.Fatalf("%s%v panics", name, a)
						}
					}
				}
			}
		}
	}
	for name := range stringFunctions {
		if name != "strings.Join" && !strings.HasPrefix(name, "strings.Split") && name != "strings.Fields" { // these need memory
			check(name, func(a [4]int64) { stringFunctions[name](&v, a) })
		}
	}
	for name := range bitFunctions {
		check(name, func(a [4]int64) { bitFunctions[name](&v, [3]int64(a[:3])) })
	}
	if found == 0 {
		t.Error("nothing panics")
	}
}

type checkedWorker int

// laneReader starts three workers that mark their slots, and a reader. A
// further actor multiplies the states that the search visits by steps.
func laneReader(s *Scenario, read func(a *Actor, mu *sync.Mutex, slots []int, total *int), steps int) {
	var mu sync.Mutex
	slots, total := make([]int, 3), 0
	for id := range checkedWorker(3) {
		s.Go("worker", func(*Actor) {
			mu.Lock()
			slots[id] = 1
			total++
			mu.Unlock()
		})
	}
	s.Go("reader", func(a *Actor) { read(a, &mu, slots, &total) })
	Lanes(s, 0, slots)
	s.Go("other", func(a *Actor) {
		for range steps {
			a.Step("other")
		}
	})
}

// TestLaneChecker makes the reduction wrong, so that only the tests during the
// walk can tell. The search must find each failure, and it must pass a program
// without one.
func TestLaneChecker(t *testing.T) {
	defer func() { symcheck.Fault = 0 }()
	for _, test := range []struct {
		name  string
		fault int
		drops bool // the search must notice the fault
		fails bool
		setup func(*Scenario)
	}{
		{"one position", symcheck.Scan, true, true, func(s *Scenario) {
			laneReader(s, func(a *Actor, mu *sync.Mutex, slots []int, total *int) {
				mu.Lock()
				if slots[2] == 1 && *total == 1 {
					panic("found")
				}
				mu.Unlock()
			}, 200)
		}},
		// Only the state shows the difference before the last step.
		{"two steps later", symcheck.Scan, true, true, func(s *Scenario) {
			laneReader(s, func(a *Actor, mu *sync.Mutex, slots []int, total *int) {
				mu.Lock()
				first, n := slots[2], *total
				mu.Unlock()
				a.Step("one")
				a.Step("two")
				if first == 1 && n == 1 {
					panic("found")
				}
			}, 200)
		}},
		{"unused difference", symcheck.Scan, true, false, func(s *Scenario) {
			laneReader(s, func(a *Actor, mu *sync.Mutex, slots []int, total *int) {
				mu.Lock()
				first := slots[2]
				mu.Unlock()
				a.Step("one")
				if first > 1 {
					panic("found")
				}
			}, 200)
		}},
		{"loop", symcheck.Scan, false, false, func(s *Scenario) {
			laneReader(s, func(a *Actor, mu *sync.Mutex, slots []int, total *int) {
				mu.Lock()
				n := 0
				for i := range slots {
					n += slots[i]
				}
				if n != *total {
					panic("found")
				}
				mu.Unlock()
			}, 200)
		}},
		{"chosen index", symcheck.Index, true, true, func(s *Scenario) {
			laneReader(s, func(a *Actor, mu *sync.Mutex, slots []int, total *int) {
				i := checkedWorker(a.Choose("slot", len(slots)))
				a.Step("chosen")
				mu.Lock()
				if slots[i] == 1 && *total == 1 {
					panic("found")
				}
				mu.Unlock()
			}, 200)
		}},
	} {
		symcheck.Fault = test.fault
		checkLanes(t, test.name, test.setup, test.drops, test.fails)
	}

	// Each worker publishes its slot, and a later step of the others
	// compares it.
	publish := func(s *Scenario) {
		var mu sync.Mutex
		slots, done := make([]int, 3), false
		var p *int
		for id := range checkedWorker(3) {
			s.Go("worker", func(*Actor) {
				mu.Lock()
				if p == nil {
					p = &slots[id]
				}
				mu.Unlock()
				mu.Lock()
				if !done && p != &slots[id] {
					panic("found")
				}
				done = true
				mu.Unlock()
			})
		}
		Lanes(s, 0, slots)
	}
	for _, fault := range []int{symcheck.Ref, symcheck.Skip} {
		symcheck.Fault = fault
		checkLanes(t, fmt.Sprintf("publish with fault %d", fault), publish, true, true)
	}
	// Without a fault nothing drops the symmetry.
	symcheck.Fault = 0
	checkLanes(t, "publish", publish, false, true)
}

func checkLanes(t *testing.T, name string, setup func(*Scenario), drops, fails bool) {
	t.Helper()
	m, err := Compile(setup)
	if err != nil {
		t.Fatal(name, err)
	}
	for _, off := range []bool{true, false} {
		m.untested = off
		got, err := m.Explore(Options{Symmetry: true})
		if off {
			// The search tries every index, so it finds this failure anyway.
			if drops && fails && err != nil && symcheck.Fault != symcheck.Index {
				t.Errorf("%s: the fault hides no failure: %v", name, err)
			}
			continue
		}
		if drops != (got.SymmetryDropped != "") || fails != (err != nil) || !fails && !got.Complete {
			t.Errorf("%s: %+v %v", name, got, err)
		}
		t.Log(name, got.SymmetryDropped)
	}
}
