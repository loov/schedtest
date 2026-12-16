package modeltest

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

type worker int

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
	if m.Search(t, schedtest.Options{Symmetry: true}) != got || len(states) != got.Steps {
		t.Fatal(states)
	}
	for _, s := range states {
		m.Offer(s, 0)
	}
}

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
	// Wrapping a callback forces the general search with persistent IDs.
	check := m.Check
	m.Check = func(s schedtest.ModelState) error { return check(s) }
	if want := m.Search(t, o); got != want {
		t.Fatal(got, want)
	}
}

func TestInferLanes(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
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
	})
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
	// Observing stable state IDs forces the full snapshot path.
	m.Check = func(schedtest.ModelState) error { return nil }
	want := m.Search(t, schedtest.Options{Symmetry: true})
	if got != want {
		t.Fatal(got, want)
	}
	if parallel := m.Search(t, schedtest.Options{Symmetry: true, Workers: 4}); parallel != want {
		t.Fatal(parallel, want)
	}
}

// Compare the bitmap walk with the same symmetry rules on immutable
// snapshots. A step can change shared memory, one lane or every lane.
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
		check := m.Check
		m.Check = func(s schedtest.ModelState) error { return check(s) }
		if want := m.Search(t, opts); got != want {
			t.Fatal(got, want)
		}
	})
}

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
