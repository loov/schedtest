package schedtest

import (
	"context"
	"fmt"
	"go/token"
	"go/types"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"weak"

	"github.com/loov/schedtest/internal/runtime/memory"
	"github.com/loov/schedtest/internal/symcheck"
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
		s := &image{modelExecution: &modelExecution{indexed: l}, actors: make([]thread, 2)}
		s.actors[index].mutex = addr
		n := laneNamer{image: s, index: index}
		key, pins := n.laneActor()
		return key.mutex, pins | *n.pins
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
	c := &laneScan{image: &image{modelExecution: &modelExecution{compiledProgram: new(compiledProgram)}}}
	inside := 0
	for name, op := range intrinsics {
		if !c.suspends(&ssa.Call{}, op) {
			if inside++; !op.has(invisible) || op.gap == gapBefore || op.gap == gapCount {
				t.Errorf("the scan lets no other actor run at %s", name)
			}
		}
	}
	if !c.suspends(&ssa.Go{}, nil) {
		t.Error("the scan lets no other actor run at a go statement")
	}
	// With SharedMemory the interpreter stops at whatever touches the heap.
	shared := &laneScan{image: &image{modelExecution: &modelExecution{compiledProgram: &compiledProgram{analysis: analysis{sharedMemory: true}}}}}
	for _, ins := range []ssa.Instruction{&ssa.Store{}, &ssa.UnOp{Op: token.MUL}, &ssa.MapUpdate{}, &ssa.Next{}} {
		if c.suspends(ins, nil) || !shared.suspends(ins, nil) {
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
	v.image = &image{modelExecution: &modelExecution{tuples: map[string]int64{}, strings: map[string]int64{}}}
	args := []int64{v.modelExecution.str(""), v.modelExecution.str("a"), -1 << 63, -1, 0, 1, 1<<63 - 1}
	try := func(call func()) (failed bool) {
		defer func() {
			switch e := recover().(type) {
			case nil:
			case runtimeError, plainPanic:
				failed = true
			case limitation, libraryPanic:
				failed = true
			case runtime.Error:
				// A text that does not exist is no argument of a program.
				failed = !strings.Contains(e.Error(), "index out of range")
			default:
				panic(e)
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
						if found++; intrinsics[name].has(total) {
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
	for _, name := range []string{"time.Time.Add", "time.Time.Sub"} {
		check(name, func(a [4]int64) { intrinsics[name].run(&v, runs, nil, a) })
	}
	for _, funcs := range []map[string]wordFunc{bitFunctions, floatFunctions} {
		for name, fn := range funcs {
			check(name, func(a [4]int64) { fn(&v, a) })
		}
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
		// A step from the renamed state runs the invariants on what it leads to.
		{"invariant", symcheck.Scan, true, true, func(s *Scenario) {
			var mu sync.Mutex
			slots := make([]int, 3)
			for id := range checkedWorker(3) {
				s.Go("worker", func(*Actor) {
					mu.Lock()
					slots[id]++
					mu.Unlock()
				})
			}
			Lanes(s, 0, slots)
			s.Invariant(func() bool { return slots[2] == 0 || slots[0]+slots[1] > 0 })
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
	// Here no worker is skipped for another one that p tells apart, so only
	// the keys show that states with different values behind p were merged.
	symcheck.Fault = symcheck.Ref
	checkLanes(t, "value behind a pointer", func(s *Scenario) {
		var mu sync.Mutex
		slots, total := make([]int, 2), 0
		var p *int
		for id := range checkedWorker(2) {
			s.Go("worker", func(a *Actor) {
				publish := a.Choose("publish", 2) == 0
				mu.Lock()
				total++
				slots[id] = total
				if publish && p == nil {
					p = &slots[id]
				}
				mu.Unlock()
			})
		}
		s.Go("reader", func(*Actor) {
			mu.Lock()
			if total == 2 && p != nil && *p == 2 {
				panic("found")
			}
			mu.Unlock()
		})
		Lanes(s, 0, slots)
	}, true, true)
	// Without a fault nothing drops the symmetry.
	symcheck.Fault = 0
	checkLanes(t, "publish", publish, false, true)
}

// TestLaneCheckerFault renames the lanes of one state wrongly, in ways that no
// known program does. The checks of the choices and of the clock compare what
// the renamed state offers before they take a step from it, which can only
// start with a choice that it has.
func TestLaneCheckerFault(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		slots := make([]int, 2)
		for id := range checkedWorker(2) {
			s.Go("worker", func(a *Actor) { slots[id] = a.Choose("value", 2) })
		}
		s.Go("sleeper", func(*Actor) { time.Sleep(3 * time.Nanosecond) })
		Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	p := m.model
	p.mu.Lock()
	defer p.mu.Unlock()
	k := newLaneChecker(p, p.indexed, false, time.Time{})
	s := p.view(m.Initial)
	for actor := range s.actors {
		n := new(image)
		if !k.step(n, s, Choice{Actor: actor}) || n.failure != "" {
			t.Fatal(n.failure)
		}
		s = n
	}
	// A choice can run past the limit after mirror has checked the clock.
	k.deadline = time.Unix(1, 0)
	k.match(s, s, nil, Choice{}, Choice{}, 2, k.orders[0])
	if k.err == nil || !k.err.cut {
		t.Error("did not stop between variants", k.err)
	}
	k.err, k.deadline = nil, time.Time{}
	r := k.l.newRenaming(k.orders[0])
	fault := func(*image) {}
	k.l.renamings[string([]byte{1, 0, 0, 0})] = &renaming{apply: func(s, n *image) (*image, bool) {
		out, ok := r.apply(s, n)
		fault(out)
		return out, ok
	}}
	offer := func(n *image) { n.actors[1].variants++ }
	clock := func(n *image) { n.actors[2].wake++ }
	checks := map[string]func(){
		"checkOffers": func() { k.checkOffers(s) },
		// Without a key only a Group skips the other two tests.
		"arrived": func() {
			k.group = true
			k.arrived(nil, 0, false, func() *image { return s })
			k.group = false
		},
		"choice": func() {
			c := Choice{Actor: 0}
			if !k.step(&k.next, s, c) {
				t.Fatal(k.next.failure)
			}
			k.mirror(s, &k.next, c)
		},
		"clock": func() {
			c := Choice{Actor: -1, Delay: s.delay()}
			if !k.step(&k.next, s, c) {
				t.Fatal(k.next.failure)
			}
			k.mirror(s, &k.next, c)
		},
	}
	for _, test := range []struct {
		check string
		fault func(*image)
		want  string
	}{
		{"checkOffers", offer, "the choices of actor 0 depend on"},
		{"arrived", offer, "the choices of actor 0 depend on"},
		{"choice", offer, "actor 0 has 2 choices, but 3 as actor 1"},
		{"clock", clock, "the clock depends on"},
	} {
		k.err, fault = nil, func(*image) {}
		if checks[test.check](); k.err != nil {
			t.Error(test.check, k.err)
		}
		fault = test.fault
		if checks[test.check](); k.err == nil || !strings.Contains(k.err.what, test.want) {
			t.Error(test.check, k.err)
		}
	}
}

// TestLaneCheckerRate checks how many of the states with these counts the test
// takes. It takes all up to symcheck.States and half as many again after each
// doubling.
func TestLaneCheckerRate(t *testing.T) {
	const keys = 4096
	n := symcheck.States
	for _, test := range []struct{ states, share int }{{0, 1}, {1, 1}, {n, 1}, {n + 1, 2}, {2 * n, 2}, {2*n + 1, 4}, {4 * n, 4}, {4*n + 1, 8}} {
		k := laneChecker{every: n, states: test.states}
		took := 0
		for key := range int64(keys) {
			if k.selected([]int64{key}) {
				took++
			}
		}
		if want := keys / test.share; took < want*9/10 || took > want*11/10 {
			t.Errorf("%d of %d keys at state %d, want one in %d", took, keys, test.states, test.share)
		}
	}
}

// TestSameImage has a decision for each field of image. One that differs has to
// make sameImage return false, unless the reason says why it does not matter.
// TestActorKey and TestFrameKey do the same for the parts of a thread.
func TestSameImage(t *testing.T) {
	const derived, transient = "follows from the compared fields", "only used within a step"
	fields := map[string]any{
		"flat":      func(s *image) { s.flat = []int64{1} },
		"tree":      func(s *image) { s.tree = memory.Restore(1, 0) },
		"size":      func(s *image) { s.size++ },
		"actors":    func(s *image) { s.actors = make([]thread, 1) },
		"now":       func(s *image) { s.now++ },
		"timers":    func(s *image) { s.timers = make([]timer, 1) },
		"misused":   func(s *image) { s.misused = true },
		"violation": func(s *image) { s.violation = true },
		"limited":   func(s *image) { s.limited = true },
		"failure":   func(s *image) { s.failure = "found" },
		"panicType": func(s *image) { s.panicType = "string" },
		// The layout ID stands for the address, size and type of each
		// object of the moving heap. The others never change.
		"lastLayout":     func(s *image) { s.lastLayout++ },
		"objects":        "lastLayout names them",
		"modelExecution": "both images belong to one execution",
		"log":            "only a replay for a report writes it",
		"peer":           "only ModelCompare has one, and it merges no states",
		"mismatch":       "only ModelCompare sets it",
		"tracking":       transient,
		"exactWords":     transient,
		"moved":          transient,
		"stepBase":       transient,
		"uncounted":      "only the replay for a report sets it",
		"closed":         derived, // from the heap roots
		"heapTouched":    transient,
	}
	typ := reflect.TypeFor[image]()
	for i := range typ.NumField() {
		name := typ.Field(i).Name
		var a, b image
		switch f := fields[name].(type) {
		case nil:
			t.Errorf("sameImage has no decision for image.%s", name)
		case func(*image):
			if f(&b); !sameImage(&a, &a) || sameImage(&a, &b) || sameImage(&b, &a) {
				t.Errorf("sameImage ignores image.%s", name)
			}
		}
		delete(fields, name)
	}
	if len(fields) > 0 {
		t.Errorf("no such fields: %v", fields)
	}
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

// BenchmarkLaneChecker measures the test on 52,000 and 91,000 states whose steps
// the walk mostly takes from its cache, so the test costs a large share.
func BenchmarkLaneChecker(b *testing.B) {
	for _, steps := range []int{30, 35} {
		for _, test := range []bool{false, true} {
			b.Run(fmt.Sprintf("steps=%d/check=%v", steps, test), func(b *testing.B) {
				m, err := CompileCase(steps, func(s *Scenario, steps int) {
					slots := make([]int, 4)
					for id := range checkedWorker(4) {
						s.Go("worker", func(a *Actor) {
							for range steps {
								a.Step("add")
								slots[id]++
							}
						})
					}
					Lanes(s, 0, slots)
				})
				if err != nil {
					b.Fatal(err)
				}
				m.untested = !test
				var st Stats
				for b.Loop() {
					st, err = m.Explore(Options{Symmetry: true})
					if err != nil || !st.Complete || st.SymmetryDropped != "" {
						b.Fatal(st, err)
					}
				}
				b.ReportMetric(float64(st.States), "states")
			})
		}
	}
}

type laneNode[T any] struct {
	Next []laneNode[T]
	N    T
}

func TestLaneRecursiveFacts(t *testing.T) {
	type node = laneNode[int]
	_, err := Compile(func(s *Scenario) {
		slots := make([]int, 2)
		var saved []node
		for id := range checkedWorker(2) {
			s.Go("worker", func(a *Actor) {
				nodes := make([]node, 2)
				i := a.Choose("pick", 2)
				nodes[i] = node{Next: nodes, N: 2}
				saved = nodes
				slots[id] = saved[i].N
			})
		}
		Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLaneIndexAfterCycle(t *testing.T) {
	o := &laneObject{}
	f := &laneFact{object: o}
	other := &laneFact{}
	o.cells = map[int64]*laneFact{0: {parts: []lanePart{{0, f}, {1, other}}}}
	c := new(laneScan)
	c.choices = []bool{false}
	if f.holdsIndex() || c.carries(f) {
		t.Fatal("cycle alone names no worker")
	}
	other.index, other.place = true, true
	if !f.holdsIndex() || !c.carries(f) {
		t.Fatal("missed worker after cycle")
	}
	o.escaped = true
	if !f.holdsIndex() || c.carries(f) {
		t.Fatal("escaped object")
	}
}

func TestLaneSuspendedCallback(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		slots := make([]int, 2)
		for id := range checkedWorker(2) {
			s.Go("worker", func(*Actor) {
				time.AfterFunc(time.Second, func() {
					v := struct{ I checkedWorker }{id}
					time.Sleep(time.Second)
					slots[v.I]++
				})
			})
		}
		Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, walk := range []bool{true, false} {
		if !walk {
			m.walkFactory = nil
		}
		st, err := m.Explore(Options{Symmetry: true})
		if err != nil || !st.Complete || st.SymmetryDropped != "" {
			t.Fatal(walk, st, err)
		}
	}
}

func TestLaneStackPins(t *testing.T) {
	l := &lanes{n: 2}
	l.all = 3
	s := &image{modelExecution: &modelExecution{indexed: l}, actors: []thread{{stack: []int64{0, 1}}, {stack: []int64{1, 0}}}}
	r := laneRole{words: []indexWord{{in: behind, at: 1, lanes: map[int64]laneSet{0: 1, 1: 2}}}}
	for id, want := range []laneSet{2, 1} {
		if got := r.lanes(s, id, stackBase); got != want || l.loaded {
			t.Fatal(id, got, l.loaded)
		}
	}
}

// A bounded search can encounter a choice too wide to enumerate or double.
func TestLaneWideChoice(t *testing.T) {
	setup := func(s *Scenario) {
		slots := make([]int, 2)
		for id := range checkedWorker(2) {
			s.Go("worker", func(a *Actor) { slots[id] = a.Choose("pick", int(^uint(0)>>2)+1) })
		}
		Lanes(s, 0, slots)
	}
	// Avoid enumerating an intentionally enormous choice in crosscheck.
	m, err := (ModelConfig{}).compileScenario(setup, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	st, err := m.Explore(Options{Symmetry: true, MaxRuns: 1})
	if err != nil || st.Runs != 1 || st.Complete || st.SymmetryDropped == "" {
		t.Fatal(st, err)
	}
}

// An expired deadline trips the first mirrored step. Forking the walk
// must still mirror it, even when timers disable the step cache.
func TestLaneForkChecks(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		slots := make([]int, 2)
		for id := range checkedWorker(2) {
			s.Go("worker", func(*Actor) { time.Sleep(time.Second); slots[id]++ })
		}
		Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	for forks := range 3 {
		w := m.model.laneWalk()
		w.testSymmetry(time.Unix(1, 0))
		for range forks {
			w = w.forkWalk(w.Initial)
		}
		err := w.Check(w.Resume(w.Initial, Choice{}))
		if e, ok := err.(*asymmetry); !ok || !e.cut {
			t.Errorf("%d forks: %v", forks, err)
		}
	}
}

// BenchmarkLaneKey exercises a warm lane with no references, then one
// with both a wait and a pointer into another lane.
func BenchmarkLaneKey(b *testing.B) {
	for _, refs := range []bool{false, true} {
		b.Run(fmt.Sprintf("pointers=%v", refs), func(b *testing.B) {
			l := &lanes{n: 2, captures: make([]int64, 2), columns: []object{{base: 1, size: 1}}, laneRefs: laneRefs{
				names: []laneSet{0, 1, 2}, slots: make([][]laneCell, 2), own: make([][]laneWord, 2), timers: make([][]laneTimer, 2), shapes: make([]int64, 2),
			}}
			s := &image{modelExecution: &modelExecution{indexed: l, values: [][]int64{nil}, tuples: map[string]int64{}}, actors: make([]thread, 2), flat: []int64{0, 2, 0}}
			if refs {
				s.actors[0].mutex = 1
				l.slots[0] = []laneCell{{rootCell: rootCell{0, traceAddress, types.NewPointer(types.Typ[types.Int])}}}
			}
			id, pins := s.laneKey(0)
			b.ReportAllocs()
			for b.Loop() {
				if got, set := s.laneKey(0); got != id || set != pins {
					b.Fatal(got, set)
				}
			}
		})
	}
}

func TestOversizedLanes(t *testing.T) {
	p := &modelExecution{compiledProgram: &compiledProgram{reference: true}, fixedEnd: 10000, indexed: &lanes{n: 65}}
	p.copies = []*image{{modelExecution: p, actors: make([]thread, 65)}}
	var m Machine[ModelState]
	p.indexedReduction(&m)
	if m.Canonical != nil || len(p.indexed.shared) != 0 || len(p.indexed.captures) != 0 {
		t.Fatal("scanned oversized lanes")
	}
}

// TestLaneSharedSpans checks that coalescing shared words preserves the
// order of a key across page boundaries, columns and scratch.
func TestLaneSharedSpans(t *testing.T) {
	l := &lanes{n: 2, columns: []object{{base: 5, size: 2}}, laneRefs: laneRefs{
		slots: make([][]laneCell, 2), own: make([][]laneWord, 2), timers: make([][]laneTimer, 2), shapes: make([]int64, 2), pins: map[int64]laneSet{},
	}}
	p := &modelExecution{indexed: l, values: [][]int64{nil}, tuples: map[string]int64{}, fixedEnd: 80, scratchRanges: []object{{base: 57, size: 10}}}
	p.initPages()
	s := &image{modelExecution: p, actors: make([]thread, 2)}
	want := []int64{s.now}
	for i := int64(1); i < p.fixedEnd; i++ {
		s.store(i, i)
		if !(5 <= i && i < 9 || 57 <= i && i < 67) {
			want = append(want, i)
		}
	}
	s.commitPages()
	if reason := p.findCaptures(s); reason != "" || len(l.shared) != 3 {
		t.Error(reason, len(l.shared))
	}
	var e laneEntry
	s.laneIDs(&e, nil)
	if !slices.Equal(p.values[e.shared], want) {
		t.Fatal(p.values[e.shared])
	}
}

// TestRenamingLifetime uses the image embedded in a checker, as a choice
// with several variants does. A cached renaming must let the checker go.
func TestRenamingLifetime(t *testing.T) {
	p := &modelExecution{compiledProgram: &compiledProgram{reference: true}}
	p.copies = []*image{{modelExecution: p}}
	l := &lanes{n: 2, laneRefs: laneRefs{slots: make([][]laneCell, 2), own: make([][]laneWord, 2), timers: make([][]laneTimer, 2)}}
	r := l.newRenaming([]int{1, 0})
	use := func() weak.Pointer[laneChecker] {
		k := new(laneChecker)
		k.images[1] = image{modelExecution: p, actors: make([]thread, 2)}
		if _, ok := r.apply(&k.images[1], &k.steps[0]); !ok {
			t.Fatal("rename failed")
		}
		return weak.Make(k)
	}
	k := use()
	runtime.GC()
	if k.Value() != nil {
		t.Error("cached renaming kept the checker alive")
	}
	runtime.KeepAlive(r)
}

func BenchmarkLargeGroupChecker(b *testing.B) {
	p := new(modelExecution)
	b.ReportAllocs()
	for b.Loop() {
		if p.groupChecker(group{0, 1024}, time.Time{}) == nil {
			b.Fatal("no group checker")
		}
	}
}

func TestLaneOrderKey(t *testing.T) {
	p := &modelExecution{compiledProgram: &compiledProgram{reference: true}}
	p.copies = []*image{{modelExecution: p}}
	l := &lanes{n: 64, laneRefs: laneRefs{
		slots: make([][]laneCell, 64), own: make([][]laneWord, 64),
		timers: make([][]laneTimer, 64), shapes: make([]int64, 64),
	}}
	k := newLaneChecker(p, l, false, time.Time{})
	s := &image{modelExecution: p, actors: make([]thread, 64)}
	n := testing.AllocsPerRun(10, func() {
		// checkKey sorts into local scratch on each visit.
		var to [64]int
		copy(to[:], k.orders[0])
		if _, ok := s.renamed(&k.images[0], l, to[:]); !ok {
			t.Fatal("rename failed")
		}
	})
	if n != 0 {
		t.Errorf("renaming a known order allocated %g times", n)
	}
}

func TestLargeGroupOrder(t *testing.T) {
	p := &modelExecution{compiledProgram: &compiledProgram{reference: true}}
	p.copies = []*image{{modelExecution: p}}
	k := p.groupChecker(group{0, 1024}, time.Time{})
	if k.count != 1023 {
		t.Fatal(k.count)
	}
	s := &image{modelExecution: p, actors: make([]thread, 1024)}
	for i := range s.actors {
		s.actors[i].wake = int64(i)
	}
	for _, turn := range []int{0, 255, 1022, 255, 1023} {
		n, ok := s.renamed(&k.images[0], k.l, k.order(turn))
		if !ok {
			t.Fatal("rename failed")
		}
		j := turn%1023 + 1
		for i, a := range n.actors {
			want := i
			switch i {
			case 0:
				want = j
			case j:
				want = 0
			}
			if a.wake != int64(want) {
				t.Fatalf("turn %d actor %d got %d want %d", turn, i, a.wake, want)
			}
		}
	}
}

func BenchmarkLaneFact(b *testing.B) {
	c := &laneScan{facts: map[factKey]*laneFact{}}
	f := laneFact{vals: []int64{0, 1, 2, 3}}
	want := c.fact(f)
	b.ReportAllocs()
	for b.Loop() {
		if c.fact(f) != want {
			b.Fatal("fact changed")
		}
	}
}

// A reserve hint is an optional SSA operand. None of these allocations
// change the identity of the worker's slot.
func TestLaneOptionalOperands(t *testing.T) {
	_, err := (ModelConfig{MaxInstructions: 10000}).Compile(func(s *Scenario) {
		slots := make([]int, 3)
		for id := range checkedWorker(3) {
			s.Go("worker", func(*Actor) {
				m := make(map[int]int)
				other := make(map[int]int, 2)
				m[0] = 1
				other[1] = m[0]
				slots[id] = other[1]
			})
		}
		Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLaneSiteIdentity(t *testing.T) {
	scan := &laneScan{objects: map[laneAllocation]*laneObject{}}
	scan.choices = []bool{false}
	scan.choiceIDs = map[*ssa.Call]int{}
	b := &laneBody{laneScan: scan}
	x, y := new(ssa.Alloc), new(ssa.Alloc)
	if b.object(x) == b.object(y) || b.object(x) != b.object(x) {
		t.Fatal("allocation sites conflated")
	}
	a, c := new(ssa.Call), new(ssa.Call)
	if scan.choiceID(a) == scan.choiceID(c) || scan.choiceID(a) != scan.choiceID(a) {
		t.Fatal("choice sites conflated")
	}
}
func TestLaneClearColumns(t *testing.T) {
	l := &lanes{n: 2, columns: []object{{base: 1, size: 1}, {base: 3, size: 1}}}
	s := &laneScan{image: &image{modelExecution: &modelExecution{indexed: l, scratchRanges: []object{{base: 8, size: 4}}}}}
	for _, tt := range []struct {
		base, n int64
		whole   bool
	}{
		{1, 2, true}, {1, 4, true}, {3, 2, true}, {2, 2, false}, {2, 3, false}, {8, 4, true}, {9, 2, false},
	} {
		if s.wholeColumns(tt.base, tt.n) != tt.whole {
			t.Errorf("%+v", tt)
		}
	}
}

func TestLaneSetupExtent(t *testing.T) {
	scan := &laneScan{image: &image{modelExecution: &modelExecution{indexed: &lanes{n: 2}, fixedEnd: 4}}}
	scan.initial = map[int64]laneCell{1: {lanes: 1}, 8: {lanes: 2}}
	if set := scan.leads(1, 1<<40); set != 1 {
		t.Errorf("scanned past setup: %v", set)
	}
}

// TestLaneCacheContexts checks that the lane walk does not cache steps when
// the scenario uses contexts. Cancellation writes context words outside
// the stepping actor's recorded reads and writes, so a cached step would
// replay without them.
func TestLaneCacheContexts(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		slots := make([]int, 2)
		ctx, cancel := context.WithCancel(context.Background())
		for id := range 2 {
			s.Go("worker", func(*Actor) {
				if ctx.Err() == nil {
					slots[id]++
				}
				cancel()
			})
		}
		s.Go("stop", func(*Actor) { cancel() })
		Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Reduction: ReductionPartialOrder, Symmetry: true}
	if _, err := m.Explore(opts); err == nil || !strings.HasPrefix(m.Explain(opts), "invalid options") {
		t.Errorf("Explain %q Explore %v", m.Explain(opts), err)
	}
	walk := m.model.laneWalk()
	if walk.startTogether() {
		t.Fatal("lane walk caches steps of a scenario with contexts")
	}
}
