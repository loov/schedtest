package modeltest

import (
	"fmt"
	"iter"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// worker marks an actor index so ordinary integers keep their meaning under
// permutation.
type worker int

// lostWorker is an error that names a worker.
type lostWorker worker

func (w lostWorker) Error() string { return strconv.Itoa(int(w)) }

// indexed gives each worker a private slot and scratch space that expires at
// the next step.
func indexed(s *schedtest.Scenario) {
	slots := make([]int, 2)
	tmp := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			tmp[id] = 1
			slots[id] = tmp[id]
			a.Step("check")
			if slots[id] != 1 {
				panic("lost value")
			}
			slots[id]++
		})
	}
	schedtest.Lanes(s, 0, slots)
	schedtest.Scratch(s, tmp)
}

// TestLanes compares the reduced search with verification and counts the
// states saved by lane symmetry.
func TestLanes(t *testing.T) {
	m, err := schedtest.Compile(indexed)
	if err != nil {
		t.Fatal(err)
	}
	full := m.Search(t, schedtest.Options{})
	verified := m.Search(t, schedtest.Options{Verify: true, Symmetry: true})
	got := m.Search(t, schedtest.Options{Symmetry: true})
	if got != verified || got.States >= full.States {
		t.Fatal(full, verified, got)
	}
	// A caller can keep the state IDs it observes and replay from them.
	var states []schedtest.ModelState
	m.Check = func(s schedtest.ModelState) error { states = append(states, s); return nil }
	// No test tells whether that Check treats the workers alike, so the search
	// does not merge their states.
	full = m.Search(t, schedtest.Options{})
	states = nil
	if st := m.Search(t, schedtest.Options{Symmetry: true}); !strings.HasSuffix(st.SymmetryDropped, "Machine.Check") || st.States != full.States || len(states) != st.Steps {
		t.Fatal(st, states)
	}
	for _, s := range states {
		m.Offer(s, 0)
	}
}

// TestScratchRead rejects a scratch read that crosses a suspension without an
// intervening write.
func TestScratchRead(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		tmp := make([]int, 2)
		for id := range worker(2) {
			s.Go("bad", func(a *schedtest.Actor) {
				tmp[id] = 7
				a.Step("pause")
				slots[id] = tmp[id]
			})
		}
		schedtest.Lanes(s, 0, slots)
		schedtest.Scratch(s, tmp)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, opts := range []schedtest.Options{{}, {Symmetry: true}, {Symmetry: true, Verify: true}} {
		if _, err := m.Explore(opts); err == nil || !strings.Contains(err.Error(), "before overwrite") {
			t.Fatal(opts, err)
		}
	}
}

// TestVerifyIndependentKey corrupts the canonical key to check that
// verification computes its own comparison.
func TestVerifyIndependentKey(t *testing.T) {
	m, err := schedtest.Compile(indexed)
	if err != nil {
		t.Fatal(err)
	}
	if reason := m.Explain(schedtest.Options{Symmetry: true}); !strings.Contains(reason, "consecutive index") {
		t.Fatal(reason)
	}
	m.Canonical = func(schedtest.ModelState) schedtest.ModelState { return 0 }
	if _, err := m.Explore(schedtest.Options{Symmetry: true, Verify: true}); err == nil || !strings.Contains(err.Error(), "different") {
		t.Fatal(err)
	}
}

// TestLaneWalkMatchesPersistentStates compares the lane walk with persistent
// snapshots when a step changes both shared and private data.
func TestLaneWalkMatchesPersistentStates(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		var total int
		for i := range worker(2) {
			s.Go("worker", func(a *schedtest.Actor) {
				slots[i] = a.Choose("choose", 2)
				for range 2 {
					n := total
					a.Step("pause")
					total = n + slots[i]
					if total%2 == 0 {
						a.Step("even")
					}
				}
			})
		}
		schedtest.Lanes(s, 0, slots)
	}
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	o := schedtest.Options{Symmetry: true}
	got := m.Search(t, o)
	o.Graph = new(schedtest.StateGraph) // needs the persistent states
	if want := m.Search(t, o); got != want {
		t.Fatal(got, want)
	}
}

// TestInferLanes checks when the compiler recognizes a private slot from a
// captured loop index.
func TestInferLanes(t *testing.T) {
	m, err := schedtest.Compile(inferIndependentLanes)
	if err != nil {
		t.Fatal(err)
	}
	o := schedtest.Options{Symmetry: true, Verify: true}
	if why := m.Explain(schedtest.Options{Symmetry: true}); !strings.Contains(why, "2 indexed slices") || !strings.Contains(why, "indexed by id") {
		t.Fatal(why)
	}
	got := m.Search(t, o)
	if full := m.Search(t, schedtest.Options{}); got.States >= full.States {
		t.Fatal(got, full)
	}
	_, err = schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		for id := range 2 {
			s.Go("", func(*schedtest.Actor) { slots[1-id]++ })
		}
		schedtest.InferLanes(s, 0, 2)
	})
	if err == nil || !strings.Contains(err.Error(), "indexed directly") {
		t.Fatal(err)
	}
}

func inferIndependentLanes(s *schedtest.Scenario) {
	ready := make([]bool, 2)
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			slots[id] = 7
			a.Step("pause")
			ready[id] = slots[id] == 7
		})
	}
	schedtest.InferLanes(s, 0, 2)
}

// TestCachedWalk compares cached transitions with a search that must retain
// full snapshots.
func TestCachedWalk(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		values := make([]int, 4)
		var total int
		for i := range worker(4) {
			s.Go("worker", func(a *schedtest.Actor) {
				for range 3 {
					values[i]++
					total++
					a.Step("count")
				}
			})
		}
		schedtest.Lanes(s, 0, values)
	})
	if err != nil {
		t.Fatal(err)
	}
	got := m.Search(t, schedtest.Options{Symmetry: true})
	// A graph needs the persistent states.
	want := m.Search(t, schedtest.Options{Symmetry: true, Graph: new(schedtest.StateGraph)})
	if got != want {
		t.Fatal(got, want)
	}
	if parallel := m.Search(t, schedtest.Options{Symmetry: true, Workers: 4}); parallel != want {
		t.Fatal(parallel, want)
	}
}

// FuzzLaneWalk compares the bitmap walk with the same symmetry rules on
// immutable snapshots. A step can change shared memory, one lane or every
// lane.
func FuzzLaneWalk(f *testing.F) {
	f.Add(uint16(0))
	f.Add(uint16(0x1234))
	f.Add(uint16(0xffff))
	f.Fuzz(func(t *testing.T, code uint16) {
		m, err := schedtest.CompileCase(code, func(s *schedtest.Scenario, program uint16) {
			values := make([]int, 3)
			var total int
			for id := range worker(3) {
				s.Go("actor", func(a *schedtest.Actor) {
					for i := range 4 {
						op := (program >> (4 * i)) & 15
						if op&1 != 0 {
							values[id]++
						}
						if op&2 != 0 {
							total += values[id]
						}
						if op&4 != 0 {
							values[id] = total % 3
						}
						if op&8 != 0 {
							for j := range values {
								values[j]++
							}
						}
						a.Step("update")
					}
				})
			}
			schedtest.Lanes(s, 0, values)
		})
		if err != nil {
			t.Fatal(err)
		}
		opts := schedtest.Options{Symmetry: true}
		got := m.Search(t, opts)
		opts.Graph = new(schedtest.StateGraph) // needs the persistent states
		if want := m.Search(t, opts); got != want {
			t.Fatal(got, want)
		}
	})
}

// TestParallelLaneWalk checks that parallel workers share the orbit and
// transition caches and match serial coverage.
func TestParallelLaneWalk(t *testing.T) {
	m, err := schedtest.Compile(indexed)
	if err != nil {
		t.Fatal(err)
	}
	serial := m.Search(t, schedtest.Options{Symmetry: true})
	for range 8 {
		var storage schedtest.StorageStats
		parallel := m.Search(t, schedtest.Options{Symmetry: true, Workers: 4, Storage: func(s schedtest.StorageStats) { storage = s }})
		if parallel != serial || storage.Orbits == 0 || storage.Transitions == 0 {
			t.Fatal(parallel, serial, storage)
		}
	}
	m.Search(t, schedtest.Options{Symmetry: true, Reduction: schedtest.ReductionDPOR, Verify: true})
}

// TestIndependentEntry checks that independent actor entries can be explored
// in fewer steps.
func TestIndependentEntry(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 3)
		var mu sync.Mutex
		for id := range worker(3) {
			s.Go("worker", func(*schedtest.Actor) { mu.Lock(); slots[id]++; mu.Unlock() })
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	base := m.Search(t, schedtest.Options{Symmetry: true})
	reduced := m.Search(t, schedtest.Options{Symmetry: true, Reduction: schedtest.ReductionPartialOrder})
	if reduced.Steps >= base.Steps {
		t.Fatal(base, reduced)
	}
}

// TestEntryDependency preserves a late-start failure when entry reads state
// another actor can change.
func TestEntryDependency(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		var mu sync.Mutex
		var ready bool
		for id := range worker(2) {
			s.Go("worker", func(*schedtest.Actor) {
				before := ready
				mu.Lock()
				slots[id]++
				ready = true
				if before {
					panic("late start")
				}
				mu.Unlock()
			})
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{Symmetry: true, Reduction: schedtest.ReductionPartialOrder})
	if err == nil || !strings.Contains(err.Error(), "late start") {
		t.Fatal(err)
	}
}

// TestLaneReadConflict checks that a conflicting write cannot hide a failure
// in a lane's read-only step.
func TestLaneReadConflict(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 3)
		var mu sync.Mutex
		var changed bool
		for id := range worker(3) {
			s.Go("reader", func(*schedtest.Actor) {
				mu.Lock()
				slots[id] = 1
				mu.Unlock()
				mu.Lock()
				if changed && slots[id] == 1 {
					panic("changed while unlocked")
				}
				mu.Unlock()
				mu.Lock()
				slots[id] = 2
				mu.Unlock()
			})
		}
		schedtest.Lanes(s, 0, slots)
		s.Go("writer", func(*schedtest.Actor) {
			mu.Lock()
			changed = true
			mu.Unlock()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, reduction := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionPartialOrder} {
		_, err = m.Explore(schedtest.Options{Symmetry: true, Reduction: reduction})
		if err == nil || !strings.Contains(err.Error(), "changed while unlocked") {
			t.Fatal(err)
		}
	}
}

// TestParallelLaneClock compares serial and parallel lane exploration when the
// clock can advance.
func TestParallelLaneClock(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		tick := time.NewTicker(time.Second)
		for id := range worker(2) {
			s.Go("reader", func(*schedtest.Actor) {
				<-tick.C
				slots[id]++
			})
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	want := m.Search(t, schedtest.Options{Symmetry: true})
	got := m.Search(t, schedtest.Options{Symmetry: true, Workers: 3})
	if got != want {
		t.Fatal(got, want)
	}
}

// A distinguished worker owns slot zero. The other workers keep their
// absolute indices across a lock while a timer and its closure are live.
func TestTimedLaneSubset(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 3)
		var mu sync.Mutex
		s.Go("timer", func(a *schedtest.Actor) {
			n := a.Choose("value", 2)
			time.AfterFunc(time.Second, func() {
				mu.Lock()
				slots[0] = n
				mu.Unlock()
			})
		})
		for id := worker(1); id < 3; id++ {
			s.Go("reader", func(a *schedtest.Actor) {
				i := id
				mu.Lock()
				slots[i] = slots[0]
				mu.Unlock()
			})
		}
		schedtest.Lanes(s, 1, slots[1:])
	})
	if err != nil {
		t.Fatal(err)
	}
	s := m.Resume(m.Initial, schedtest.Choice{Actor: 0})
	timed := m.Resume(s, schedtest.Choice{Actor: 0})
	if m.Delay(timed) != time.Second {
		t.Fatal("expected a pending timer")
	}
	left := m.Resume(timed, schedtest.Choice{Actor: 1})
	right := m.Resume(timed, schedtest.Choice{Actor: 2})
	if left == right || m.Canonical(left) != m.Canonical(right) || m.Representative(timed, 2) {
		t.Fatal("readers should share a representative")
	}
	other := m.Resume(s, schedtest.Choice{Actor: 0, Variant: 1})
	if m.Canonical(timed) == m.Canonical(other) {
		t.Fatal("merged different callback captures")
	}
	full := m.Search(t, schedtest.Options{})
	want := m.Search(t, schedtest.Options{Verify: true, Symmetry: true})
	for _, workers := range []int{1, 3} {
		got := m.Search(t, schedtest.Options{Workers: workers, Symmetry: true})
		if got != want || got.States >= full.States {
			t.Fatal(got, want, full)
		}
	}
}

// TestLanesUndeclaredIndex refuses symmetry when an actor indexes a slice
// that Lanes does not declare. Swapping the actors would not move flags.
func TestLanesUndeclaredIndex(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		flags := []int{1, 0}
		total := 0
		for id := range worker(2) {
			s.Go("worker", func(a *schedtest.Actor) {
				if total == 1 && flags[id] == 1 {
					panic("asymmetric")
				}
				slots[id] = 1
				a.Step("pause")
				total++
			})
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "asymmetric") {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{Symmetry: true})
	if err == nil || !strings.Contains(err.Error(), "symmetry unavailable") || !strings.Contains(err.Error(), "flags") {
		t.Fatal(err)
	}
}

// laneIndexUse runs two workers that each check use(id) after a step. The
// check fails for the worker that finished first if use tells the workers
// apart.
func laneIndexUse(s *schedtest.Scenario, use func(id worker, slots []int) bool) {
	var mu sync.Mutex
	slots := make([]int, 2)
	done := 0
	for id := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			mu.Lock()
			done++
			order := done
			mu.Unlock()
			a.Step("pause")
			if use(id, slots) && order == 1 {
				panic("asymmetric")
			}
		})
	}
	schedtest.Lanes(s, 0, slots)
}

// laneFirst fails for the worker that comes first if last says that it is the
// last one.
func laneFirst(a *schedtest.Actor, done *int, last func() bool) {
	*done++
	order := *done
	a.Step("pause")
	if last() && order == 1 {
		panic("asymmetric")
	}
}

func (id worker) last() bool { return id == 1 }

var packageSlots []int

func isOne[T ~int](x T) bool { return x == 1 }

func pick(weights []int, id worker) int { return weights[id] }

func pickAddress(slots []int, id worker) *int { return &slots[id] }

func seqTo(n int) iter.Seq[int] {
	return func(yield func(int) bool) {
		for i := 0; i < n; i++ {
			if !yield(i) {
				return
			}
		}
	}
}

// TestLanesIndexUses checks how a worker may use its index. Selecting its own
// lane, or the other one of two, treats the workers alike. Anything else can
// tell them apart, so symmetry is unavailable.
func TestLanesIndexUses(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"constant": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool { return id == 1 })
		},
		"remainder": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool { return id%2 == 1 })
		},
		"last": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool { return int(id) == len(slots)-1 })
		},
		"helper": func(s *schedtest.Scenario) {
			half := func(id worker) bool { return id == 1 }
			laneIndexUse(s, func(id worker, _ []int) bool { return half(id) })
		},
		"text": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool { return strconv.Itoa(int(id)) == "1" })
		},
		"switch": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool {
				switch id {
				case 1:
					return true
				}
				return false
			})
		},
		"mixed": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool {
				j := worker(1)
				if slots[id] < 0 {
					j = id
				}
				return slots[j] == 0
			})
		},
		"slot": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool { return slots[id] > 1 })
		},
		"other slot": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool { return slots[1-id] > 1 })
		},
		"number of the same type": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool { return id == worker(len(slots)-1) })
		},
		"captured number of the same type": func(s *schedtest.Scenario) {
			last := worker(1)
			laneIndexUse(s, func(id worker, _ []int) bool { return id == last })
		},
		"counter of the same type": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool {
				before := 0
				for i := range slots {
					if worker(i) == id {
						break
					}
					before++
				}
				return before == 1
			})
		},
		"next compared": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool { return (id+1)%2 < id })
		},
		"tail": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool { return len(slots[id:]) == 1 })
		},
		"tail loop": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool {
				after := 0
				for range slots[id+1:] {
					after++
				}
				return after == 0
			})
		},
		"capacity": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool { return cap(slots[id:id+1]) == 1 })
		},
		"half": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool { return &slots[id/2] != &slots[id] })
		},
		"parameter of a closure": func(s *schedtest.Scenario) {
			weights := []int{0, 1}
			laneIndexUse(s, func(id worker, _ []int) bool { return func(i int) bool { return weights[i] == 1 }(int(id)) })
		},
		"parameter of a function": func(s *schedtest.Scenario) {
			weights := []int{0, 1}
			laneIndexUse(s, func(id worker, _ []int) bool { return pick(weights, id) == 1 })
		},
		"local table": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool { return []int{0, 1}[id] == 1 })
		},
		"map": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool { return map[worker]int{1: 1}[id] == 1 })
		},
		"letter": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool { return "ab"[id] == 'b' })
		},
		"address": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool { return &slots[id] == &slots[1] })
		},
		"method value": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool {
				last := id.last
				return last()
			})
		},
		"struct": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool {
				x := struct{ id worker }{id}
				y := &x
				return y.id == 1
			})
		},
		"deferred": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) (last bool) {
				defer func(i worker) { last = i == 1 }(id)
				return false
			})
		},
		"iterator": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool {
				n := 0
				for range seqTo(int(id)) {
					n++
				}
				return n == 1
			})
		},
		"generic": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool { return isOne(id) })
		},
		"channel": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, _ []int) bool {
				c := make(chan worker, 1)
				c <- id
				return <-c == 1
			})
		},
		"outside the declared part": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool { return cap(slots[:id+1]) == 2 && len(slots[:id+1]) == 2 })
		},
		"slot by plain number": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool { return slots[int(uint8(id))] > 1 })
		},
		"slot by pointer": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool {
				p := &id
				return *pickAddress(slots, *p) > 1
			})
		},
		"slot by slice": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool { return slots[id : id+1 : id+1][0] > 1 })
		},
		"slot by closure": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool {
				own := func(i int) *int { return &slots[i] }
				defer func(i worker) { slots[i] = 0 }(id)
				return *own(int(id)) > 1
			})
		},
		"slot by struct": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool {
				x := struct {
					id  worker
					own *int
				}{id, &slots[id]}
				y := x
				return slots[y.id] > 1 || *y.own > 1
			})
		},
		"other slot by remainder": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool { return slots[(id+1)%2] > 1 })
		},
		"slot of a field": func(s *schedtest.Scenario) {
			w := &struct{ slots []int }{make([]int, 2)}
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					w.slots[id]++
					a.Step("pause")
					w.slots[a.Index()]++
				})
			}
			schedtest.Lanes(s, 0, w.slots)
		},
		"slot of a stored closure": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			for id := range worker(2) {
				add := func() { slots[id]++ }
				s.Go("worker", func(a *schedtest.Actor) {
					add()
					a.Step("pause")
					slots[id]++
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"stored closure": func(s *schedtest.Scenario) {
			done := 0
			slots := make([]int, 2)
			for id := range worker(2) {
				last := func() bool { return id == 1 }
				s.Go("worker", func(a *schedtest.Actor) {
					slots[id] = 1
					laneFirst(a, &done, last)
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"slot after a check": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool {
				if int(id) >= len(slots) {
					return true
				}
				return slots[id] > 0
			})
		},
		"slots in a package variable": func(s *schedtest.Scenario) {
			packageSlots = make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					a.Step("pause")
					packageSlots[id] = 1
				})
			}
			schedtest.Lanes(s, 0, packageSlots)
		},
		"slots of the others": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool {
				n := 0
				for i := range slots {
					if i != int(id) {
						n += slots[i]
					}
				}
				return n > 0
			})
		},
		"stored closure in a map": func(s *schedtest.Scenario) {
			done := 0
			slots := make([]int, 2)
			for id := range worker(2) {
				uses := map[string]func() bool{"last": func() bool { return id == 1 }}
				s.Go("worker", func(a *schedtest.Actor) {
					slots[id] = 1
					laneFirst(a, &done, uses["last"])
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"stored pointer": func(s *schedtest.Scenario) {
			done := 0
			slots := make([]int, 2)
			for id := range worker(2) {
				p := &id
				s.Go("worker", func(a *schedtest.Actor) {
					slots[id] = 1
					laneFirst(a, &done, func() bool { return *p == 1 })
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"number of the actor": func(s *schedtest.Scenario) {
			done := 0
			slots := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					slots[id] = 1
					laneFirst(a, &done, func() bool { return a.Index() == 1 })
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"next of three": func(s *schedtest.Scenario) {
			slots := make([]int, 3)
			for id := range worker(3) {
				s.Go("worker", func(a *schedtest.Actor) {
					slots[id] = 1
					a.Step("pause")
					if slots[(id+1)%3] == 1 && slots[(id+2)%3] == 0 {
						slots[id] = 2
					}
					if slots[id] == 2 {
						panic("asymmetric")
					}
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"undeclared neighbor": func(s *schedtest.Scenario) {
			done := 0
			slots := make([]int, 3)
			slots[2] = 1
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					laneFirst(a, &done, func() bool { return slots[id+1] == 1 })
				})
			}
			schedtest.Lanes(s, 0, slots[:2])
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(name, err)
		}
		_, full := m.Explore(schedtest.Options{})
		alike := strings.Contains(name, "slot")
		if (full == nil) != alike {
			t.Fatal(name, full)
		}
		stats, err := m.Explore(schedtest.Options{Symmetry: true})
		switch {
		case alike && err != nil:
			t.Error(name, err)
		case alike && stats.States >= m.Search(t, schedtest.Options{}).States:
			t.Error(name, "symmetry merged no states", m.Explain(schedtest.Options{Symmetry: true}))
		case name == "counter of the same type":
			// Unlike the others this use is allowed, and keeps states apart.
			if err == nil || !strings.Contains(err.Error(), "asymmetric") {
				t.Error(name, err)
			}
		case !alike && (err == nil || !strings.Contains(err.Error(), "symmetry unavailable")):
			t.Error(name, err)
		}
	}
	// A worker that treats one position differently is allowed, but no states
	// merge.
	for name, setup := range map[string]func(*schedtest.Scenario){
		"first slot": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool {
				slots[id] = 1
				return slots[0] == 1 && slots[1] == 0
			})
		},
		"slot before its own": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool {
				slots[id] = 1
				for i := range slots {
					if i == int(id) {
						break
					}
					if slots[i] == 0 {
						return true
					}
				}
				return false
			})
		},
		"its own slot is first": func(s *schedtest.Scenario) {
			laneIndexUse(s, func(id worker, slots []int) bool {
				slots[id] = 1
				n := 7
				for i := range slots {
					if (i == int(id)) != (i == 0) {
						n = 0
					}
				}
				return n == 7
			})
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(name, err)
		}
		for _, workers := range []int{0, 2} {
			for _, symmetry := range []bool{false, true} {
				if _, err := m.Explore(schedtest.Options{Symmetry: symmetry, Workers: workers}); err == nil {
					t.Error(name, workers, symmetry, "missed the failure")
				}
			}
		}
	}
	// The index of a plain loop, compared in the closure itself.
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		for id := range 2 {
			s.Go("worker", func(*schedtest.Actor) {
				if id == 0 {
					slots[id]++
				}
			})
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{Symmetry: true}); err == nil || !strings.Contains(err.Error(), "compared with a value") {
		t.Error("plain index:", err)
	}
	for want, setup := range map[string]func(*schedtest.Scenario){
		"the actor index changes": func(s *schedtest.Scenario) {
			slots := make([]int, 3)
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) {
					slots[id]++
					id++
				})
			}
			schedtest.Lanes(s, 0, slots[:2])
		},
		"recover a panic that shows the actor index": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) {
					defer func() { slots[id] = recover().(int) }()
					panic(int(id))
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		// The method can tell the workers apart.
		"converted to an interface": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { panic(fmt.Sprintf("lost %v", lostWorker(id))) })
			}
			schedtest.Lanes(s, 0, slots)
		},
		"compared with a value": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) {
					if id == 1 {
						slots[id]++
					}
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(want, err)
		}
		if _, err := m.Explore(schedtest.Options{Symmetry: true}); err == nil || !strings.Contains(err.Error(), want) {
			t.Error(want, err)
		}
	}
	// A loop that counts in the type of the index is no use of the index.
	m, err = schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		slots := make([]int, 2)
		for id := range worker(2) {
			s.Go("worker", func(a *schedtest.Actor) {
				mu.Lock()
				slots[id]++
				for j := range worker(2) {
					slots[j]++
				}
				mu.Unlock()
			})
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	if full, got := m.Search(t, schedtest.Options{}), m.Search(t, schedtest.Options{Symmetry: true, Verify: true}); got.States >= full.States {
		t.Error("counter:", got, full, m.Explain(schedtest.Options{Symmetry: true}))
	}
	// Workers that setup tells apart never trade places, and Explain says so.
	m, err = schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		for id := range worker(2) {
			weight := int(id)
			s.Go("worker", func(*schedtest.Actor) { slots[id] += weight })
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	if why := m.Explain(schedtest.Options{Symmetry: true}); !strings.Contains(why, "no states merge because setup gave every worker different data") {
		t.Error("weights:", why)
	}
	// The key does not follow an index in shared memory, so none can get there.
	// TestLaneForms has numbers from elsewhere that select a slot.
	m, err = schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		owner := -1
		for id := range worker(2) {
			s.Go("worker", func(*schedtest.Actor) {
				slots[id]++
				owner = int(id)
			})
		}
		s.Go("reader", func(*schedtest.Actor) { _ = owner })
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{Symmetry: true}); err == nil || !strings.Contains(err.Error(), "stored") {
		t.Error("stored index:", err)
	}
}

// TestLanesAmbiguousIndex prefers a named index over a plain loop counter
// and refuses symmetry, without failing Compile, when two captures of the
// same kind both count the actors.
func TestLanesAmbiguousIndex(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		for i := range 2 {
			id := worker(i)
			s.Go("worker", func(a *schedtest.Actor) {
				slots[i] = slots[id] + 1
				a.Step("pause")
			})
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	if why := m.Explain(schedtest.Options{Symmetry: true}); !strings.Contains(why, "worker registers") {
		t.Fatal(why)
	}
	m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
	m, err = schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		for id := range worker(2) {
			other := id
			s.Go("worker", func(a *schedtest.Actor) {
				slots[id] = int(other)
				a.Step("pause")
			})
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{Symmetry: true}); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

// TestInferLanesOtherStorage rejects an index that also selects storage
// InferLanes did not declare, such as a captured array or a field slice.
func TestInferLanesOtherStorage(t *testing.T) {
	type state struct{ flags []int }
	for name, setup := range map[string]func(*schedtest.Scenario){
		"array": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var flags [2]int
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					slots[id] = flags[id]
					a.Step("pause")
				})
			}
			schedtest.InferLanes(s, 0, 2)
		},
		"field": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			st := &state{flags: []int{1, 0}}
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					slots[id] = st.flags[id]
					a.Step("pause")
				})
			}
			schedtest.InferLanes(s, 0, 2)
		},
	} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), "outside a declared slice") {
			t.Error(name, err)
		}
	}
}

// TestLaneOther checks that symmetry accepts a worker that keeps another
// lane's slot or index.
func TestLaneOther(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"pointer": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					p := &slots[1-id]
					a.Step("pause")
					*p = 1
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"index": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					other := 1 - id
					a.Step("pause")
					slots[other] = 1
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(name, err)
		}
		m.Search(t, schedtest.Options{})
		for _, workers := range []int{1, 2} {
			_, err = m.Explore(schedtest.Options{Symmetry: true, Workers: workers})
			if err != nil {
				t.Error(name, workers, err)
			}
		}
	}
}

// lockedSlot holds a mutex inside lane-owned storage.
type lockedSlot struct {
	mu sync.Mutex
	n  int
}

// TestLaneMutexKey merges workers blocked on the mutex in their own slot.
// The key has to use the slot offset instead of the raw address.
func TestLaneMutexKey(t *testing.T) {
	t.Parallel()
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]lockedSlot, 3)
		for id := range worker(3) {
			s.Go("worker", func(a *schedtest.Actor) {
				for range 2 {
					a.Step("work")
					slots[id].mu.Lock()
					slots[id].n++
					slots[id].mu.Unlock()
				}
			})
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	got := m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
	// Keys that used raw addresses kept 99 of the 215 states.
	if full := m.Search(t, schedtest.Options{}); got.States*3 > full.States {
		t.Fatal(got, full)
	}
}

// TestLanesRange names the problem with a Lanes declaration that does
// not describe a group of actors.
func TestLanesRange(t *testing.T) {
	short := func(s *schedtest.Scenario) {
		slots := make([]int, 1)
		s.Go("worker", func(*schedtest.Actor) { slots[0]++ })
		schedtest.Lanes(s, 0, slots)
	}
	if _, err := schedtest.Compile(short); err == nil || !strings.Contains(err.Error(), "at least two elements") {
		t.Fatal(err)
	}
	outside := func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		for id := range worker(2) {
			s.Go("worker", func(*schedtest.Actor) { slots[id]++ })
		}
		schedtest.Lanes(s, 1, slots)
	}
	if _, err := schedtest.Compile(outside); err == nil || !strings.Contains(err.Error(), "outside the 2 registered actors") {
		t.Fatal(err)
	}
}

// BenchmarkLanes measures an indexed symmetry search. The workers allocate
// nothing, or an object that leads to no lane, or a closure that refers to
// their own slot. Only the last one makes the search follow the references
// of every actor.
func BenchmarkLanes(b *testing.B) {
	for _, kind := range []string{"fixed", "object", "closure"} {
		b.Run(kind, func(b *testing.B) {
			m, err := schedtest.CompileCase(kind, func(s *schedtest.Scenario, kind string) {
				slots := make([]int, 4)
				table := []*int{&slots[0], &slots[1], &slots[2], &slots[3]}
				var total int
				for id := range worker(4) {
					s.Go("worker", func(a *schedtest.Actor) {
						add := func() {}
						var own *int
						switch kind {
						case "object":
							own = new(int)
						case "closure":
							slot := &slots[id]
							add = func() { *slot++ }
						}
						for range 3 {
							a.Step("add")
							add()
							if own != nil {
								*own++
							}
							slots[id]++
							total++
						}
					})
				}
				s.Go("reader", func(a *schedtest.Actor) {
					for range 3 {
						a.Step("read")
						for _, slot := range table {
							if *slot > 100 {
								panic("too many")
							}
						}
					}
				})
				schedtest.Lanes(s, 0, slots)
			})
			if err != nil {
				b.Fatal(err)
			}
			states := 0
			for b.Loop() {
				states = m.Search(b, schedtest.Options{Symmetry: true}).States
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(states*b.N), "ns/state")
			b.ReportMetric(float64(states), "states")
		})
	}
}

type laneNode struct {
	next *laneNode
	slot *int
}

// BenchmarkLaneData measures the setup data that an indexed symmetry search
// checks. Each worker has a large buffer, or setup leaves many pointers that
// lead to no lane, or each worker allocates a list whose tail leads to its
// slot.
func BenchmarkLaneData(b *testing.B) {
	for _, kind := range []string{"buffer", "pointers", "list"} {
		b.Run(kind, func(b *testing.B) {
			m, err := schedtest.CompileCase(kind, func(s *schedtest.Scenario, kind string) {
				slots := make([]int, 4)
				var total int
				var nodes []*laneNode
				if kind == "pointers" {
					for range 512 {
						nodes = append(nodes, &laneNode{slot: &total})
					}
				}
				for id := range worker(4) {
					var buffer []int
					if kind == "buffer" {
						buffer = make([]int, 512)
					}
					s.Go("worker", func(a *schedtest.Actor) {
						var list *laneNode
						if kind == "list" {
							list = &laneNode{slot: &slots[id]}
							for range 16 {
								list = &laneNode{next: list}
							}
						}
						for range 3 {
							a.Step("add")
							if buffer != nil {
								buffer[slots[id]] = 1
							}
							slots[id]++
							total++
						}
						if kind == "list" && list.next == nil || kind == "pointers" && nodes[0].slot == nil {
							panic("lost a pointer")
						}
					})
				}
				schedtest.Lanes(s, 0, slots)
			})
			if err != nil {
				b.Fatal(err)
			}
			states := 0
			for b.Loop() {
				states = m.Search(b, schedtest.Options{Symmetry: true}).States
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(states*b.N), "ns/state")
			b.ReportMetric(float64(states), "states")
		})
	}
}

type empty struct{}

func (empty) zero() int { return 0 }

type hollow struct {
	empty
	none  [0]*int
	inner [3]empty
}

func (h hollow) size() int { return len(h.none) }

// useEmpty loads, stores and passes on values that hold nothing.
func useEmpty() int {
	p, q, list := new(empty), new(hollow), new([0]*int)
	*q = hollow{}
	q.empty = empty{}
	v := *list
	slots := make([]empty, 2)
	slots[1] = *p
	pointers := []*hollow{{}, {}}
	m := map[int]empty{1: {}}
	c := make(chan hollow, 1)
	c <- *q
	r := <-c
	var boxed any = *p
	return p.zero() + q.zero() + q.size() + len(v) + slots[1].zero() + pointers[1].size() + m[1].zero() + r.size() + boxed.(empty).zero()
}

// TestLaneEmptyStruct checks that a load of a value without fields or elements
// does not stop the search for lanes.
func TestLaneEmptyStruct(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		for id := range worker(2) {
			s.Go("worker", func(a *schedtest.Actor) {
				p := new(empty)
				a.Step("load")
				slots[id] += p.zero() + useEmpty()
			})
		}
		schedtest.InferLanes(s, 0, 2)
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{Symmetry: true})
}

// Index 128 becomes -128 as an int8 and a large positive uint64.
func TestLaneUnsignedComparison(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		for range 127 {
			s.Go("other", func(*schedtest.Actor) {})
		}
		slots := make([]int, 2)
		for id := range 2 {
			s.Go("worker", func(a *schedtest.Actor) {
				if uint64(int8(a.Index())) < 128 {
					slots[id] = 1
				}
			})
		}
		schedtest.Lanes(s, 127, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Representative != nil && !m.Representative(m.Initial, 128) {
		t.Fatal("workers 127 and 128 take different branches")
	}
}
