package modeltest

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// TestLaneReferences checks that symmetry refuses a reference to one lane's
// slot in memory that other actors can read. Sorting the lanes would not
// move the reference, so different states would share a key.
func TestLaneReferences(t *testing.T) {
	type node struct {
		slot *int
		next *node
	}
	wants := map[string]string{
		"pointer":            "owner refers to one actor",
		"inferred":           "owner refers to one actor",
		"slice":              "part refers to one actor",
		"interface":          "box refers to one actor",
		"closure":            "add refers to one actor",
		"channel":            "queue refers to one actor",
		"allocated":          "list refers to one actor",
		"setup object":       "owner refers to one actor",
		"timer":              "a pending timer refers to one actor",
		"other slot":         "actor 0 refers to another lane",
		"other actor":        "actor 2 keeps a reference",
		"kept record":        "actor 2 keeps a reference",
		"neighbour's record": "actor 0 refers to another lane",
		"part of a table":    "recs refers to one actor",
		"map entry":          "byName refers to one actor",
		"own map":            "last refers to one actor",
		"atomic pointer":     "owner refers to one actor",
		"atomic value":       "owner refers to one actor",
		"context value":      "ctx refers to one actor",
		"removed map entry":  "the actors changed some of the references",
		"slice variable":     "actor 0 refers to another lane",
		"actor":              "leader refers to one actor",
		"boxed actor":        "box refers to one actor",
		"other's actor":      "actor 1 refers to another lane",
		"other's object":     "actor 1 refers to another lane",
	}
	for name, setup := range map[string]func(*schedtest.Scenario){
		"pointer": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var owner *int
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { owner = &slots[id] })
			}
			schedtest.Lanes(s, 0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = owner })
		},
		"inferred": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var owner *int
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { owner = &slots[id] })
			}
			schedtest.InferLanes(s, 0, 2)
			s.Go("reader", func(*schedtest.Actor) { _ = owner })
		},
		"slice": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var part []int
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { part = slots[:id+1] })
			}
			schedtest.Lanes(s, 0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = part })
		},
		"interface": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var box any
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { box = &slots[id] })
			}
			schedtest.Lanes(s, 0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = box })
		},
		"closure": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var add func()
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { add = func() { slots[id]++ } })
			}
			schedtest.Lanes(s, 0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = add })
		},
		"channel": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			queue := make(chan *int, 2)
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { queue <- &slots[id] })
			}
			schedtest.Lanes(s, 0, slots)
		},
		"allocated": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var list *node
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { list = &node{&slots[id], list} })
			}
			schedtest.Lanes(s, 0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = list })
		},
		"setup object": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var owner *node
			for id := range worker(2) {
				n := &node{slot: &slots[id]}
				s.Go("worker", func(*schedtest.Actor) { owner = n })
			}
			schedtest.Lanes(s, 0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = owner })
		},
		"timer": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { time.AfterFunc(time.Second, func() { slots[id]++ }) })
			}
			schedtest.Lanes(s, 0, slots)
		},
		"other slot": func(s *schedtest.Scenario) {
			slots := make([]node, 2)
			values := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) { slots[id].slot = &values[1-id] })
			}
			schedtest.Lanes(s, 0, slots)
			schedtest.Lanes(s, 0, values)
		},
		"other actor": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { slots[id]++ })
			}
			s.Go("reader", func(a *schedtest.Actor) {
				p := &slots[0]
				a.Step("keep")
				_ = *p
			})
			schedtest.Lanes(s, 0, slots)
		},
		"kept record": func(s *schedtest.Scenario) {
			// The record leads to the slot, so holding it across a step is
			// the same as holding the slot.
			slots := make([]int, 2)
			recs := []*node{{slot: &slots[0]}, {slot: &slots[1]}}
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { slots[id]++ })
			}
			s.Go("reader", func(a *schedtest.Actor) {
				r := recs[0]
				a.Step("keep")
				_ = *r.slot
			})
			schedtest.Lanes(s, 0, slots)
		},
		"neighbour's record": func(s *schedtest.Scenario) {
			slots := make([]int, 3)
			recs := []*node{{slot: &slots[0]}, {slot: &slots[1]}, {slot: &slots[2]}}
			next := func(id worker) *node { return recs[(id+1)%3] }
			for id := range worker(3) {
				s.Go("worker", func(a *schedtest.Actor) {
					r := next(id)
					a.Step("keep")
					slots[id] = *r.slot
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"part of a table": func(s *schedtest.Scenario) {
			slots := make([]int, 3)
			recs := []*node{{slot: &slots[0]}, {slot: &slots[1]}, {slot: &slots[2]}}
			for id := range worker(3) {
				s.Go("worker", func(*schedtest.Actor) { slots[id]++ })
			}
			s.Go("reader", func(*schedtest.Actor) { recs = recs[1:] })
			schedtest.Lanes(s, 0, slots)
		},
		"map entry": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			byName := map[string]*int{"a": &slots[0], "b": &slots[1]}
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { byName["last"] = &slots[id] })
			}
			schedtest.Lanes(s, 0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = byName["last"] })
		},
		"own map": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var last map[string]*int
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { last = map[string]*int{"own": &slots[id]} })
			}
			schedtest.Lanes(s, 0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = last })
		},
		"atomic pointer": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var owner atomic.Pointer[int]
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { owner.Store(&slots[id]) })
			}
			schedtest.Lanes(s, 0, slots)
		},
		"atomic value": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var owner atomic.Value
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { owner.Store(&slots[id]) })
			}
			schedtest.Lanes(s, 0, slots)
		},
		"context value": func(s *schedtest.Scenario) {
			type key struct{}
			slots := make([]int, 2)
			ctx := context.Background()
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { ctx = context.WithValue(ctx, key{}, &slots[id]) })
			}
			schedtest.Lanes(s, 0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = ctx })
		},
		"removed map entry": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			byName := map[string]*int{"a": &slots[0], "b": &slots[1]}
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { slots[id]++ })
			}
			s.Go("reader", func(*schedtest.Actor) { delete(byName, "a") })
			schedtest.Lanes(s, 0, slots)
		},
		"slice variable": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					p := slots[1-id : 2-id]
					a.Step("keep")
					p[0]++
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"actor": func(s *schedtest.Scenario) {
			var leader *schedtest.Actor
			slots := make([]int, 2)
			total, n := 0, 0
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					if leader == nil {
						leader = a
					}
					slots[id] = 1 + a.Choose("value", 2)
					total += slots[id]
					n++
					a.Step("wait")
					if n == 2 && total == 3 && leader == a && slots[id] == 3 {
						panic("unreachable")
					}
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"boxed actor": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var box any
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) { slots[id]++; box = a })
			}
			schedtest.Lanes(s, 0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = box })
		},
		"other's actor": func(s *schedtest.Scenario) {
			slots := make([]struct{ peer *schedtest.Actor }, 2)
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) { slots[1-id].peer = a })
			}
			schedtest.Lanes(s, 0, slots)
		},
		"other's object": func(s *schedtest.Scenario) {
			slots := make([]node, 3)
			for id := range worker(3) {
				s.Go("worker", func(a *schedtest.Actor) {
					// The slot of another worker leads here through an
					// object that this worker allocated.
					slots[(id+1)%3].next = &node{slot: slots[id].slot}
					slots[id].slot = new(int)
					slots[(id+1)%3].next.next = &slots[id]
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Error(name, err)
			continue
		}
		m.Search(t, schedtest.Options{})
		want := wants[name]
		if want == "" {
			t.Errorf("%s has no expected message", name)
		}
		for _, o := range []schedtest.Options{{Symmetry: true}, {Symmetry: true, Workers: 2}, {Symmetry: true, Verify: true}} {
			_, err = m.Explore(o)
			if _, failed := errors.AsType[*schedtest.Failure](err); failed || err == nil || !strings.Contains(err.Error(), "symmetry unavailable: Lanes: "+want) {
				t.Errorf("%s %+v: want %q: %v", name, o, want, err)
			}
		}
	}
}

// TestLaneErrorNames checks that a lane error names the variable, field or
// element that holds the reference as the source does.
func TestLaneErrorNames(t *testing.T) {
	type world struct {
		owner  *int
		table  []*int
		byName map[string]*int
	}
	for _, want := range []string{"w.owner", "w.table[1]", "w.byName"} {
		m, err := schedtest.CompileCase(want, func(s *schedtest.Scenario, kind string) {
			slots := make([]int, 2)
			w := &world{table: make([]*int, 2), byName: map[string]*int{}}
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) {
					switch kind {
					case "w.owner":
						w.owner = &slots[id]
					case "w.table[1]":
						w.table[1] = &slots[id]
					case "w.byName":
						w.byName["a"] = &slots[id]
					}
				})
			}
			schedtest.Lanes(s, 0, slots)
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{Symmetry: true}); err == nil || !strings.Contains(err.Error(), "Lanes: "+want+" refers to") {
			t.Errorf("want %s: %v", want, err)
		}
	}
}

// TestLaneClearedPointer checks a table of slots in which an actor clears one
// pointer. The pointer that is left names one worker, although it still has
// its value from setup. Symmetry used to miss the failure.
func TestLaneClearedPointer(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		table := []*int{&slots[0], &slots[1]}
		done := 0
		for id := range worker(2) {
			s.Go("worker", func(a *schedtest.Actor) {
				if table[0] != nil && table[1] != nil {
					return
				}
				flip := 0
				if table[0] == nil {
					flip = 1
				}
				slots[id] = (a.Choose("value", 2) + flip) % 2
				done++
			})
		}
		s.Go("reader", func(a *schedtest.Actor) {
			table[a.Choose("clear", 2)] = nil
			a.Step("read")
			for _, p := range table {
				if done == 2 && p != nil && *p == 1 && slots[0]+slots[1] == 1 {
					panic("left the larger one")
				}
			}
		})
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "left the larger one") {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{Symmetry: true}); err == nil || !strings.Contains(err.Error(), "changed some of the references") {
		t.Fatal(err)
	}
}

// TestLaneMapEdit checks that an entry without a slot leaves the entries that
// setup stored in the same map alone.
func TestLaneMapEdit(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		byName := map[string]*int{"a": &slots[0], "b": &slots[1]}
		other := new(int)
		for id := range worker(2) {
			s.Go("worker", func(a *schedtest.Actor) {
				byName["c"] = other
				a.Step("write")
				slots[id]++
				delete(byName, "c")
			})
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	full, got := m.Search(t, schedtest.Options{}), m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
	if got.States >= full.States {
		t.Fatal(full, got)
	}
}

// TestLaneCommonData checks that symmetry accepts references to setup data
// that leads to all slots, even if it leads to one slot as well.
func TestLaneCommonData(t *testing.T) {
	type record struct {
		slot  *int
		world any
	}
	type queue struct {
		slots  []int
		leader *int
		recs   []*record
	}
	type view struct {
		first *record
		recs  []*record
	}
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 3)
		q := &queue{slots: slots, leader: &slots[0]}
		for id := range worker(3) {
			q.recs = append(q.recs, &record{&slots[id], q})
		}
		index := &view{q.recs[1], q.recs}
		var current *queue
		var last *view
		var table []*record
		for id := range worker(3) {
			s.Go("worker", func(a *schedtest.Actor) {
				own := q.recs[a.Index()]
				a.Step("keep")
				*own.slot++
				slots[id]++
			})
		}
		s.Go("reader", func(a *schedtest.Actor) {
			current, table = q, q.recs
			held := index
			a.Step("switch")
			last = held
			if len(table) != 3 || *q.leader > 2 || last != index {
				panic("wrong table")
			}
		})
		schedtest.Lanes(s, 0, slots)
		s.Invariant(func() bool { return current == nil || len(current.recs) == 3 })
	})
	if err != nil {
		t.Fatal(err)
	}
	full := m.Search(t, schedtest.Options{})
	got := m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
	if walk := m.Search(t, schedtest.Options{Symmetry: true}); walk != got || got.States >= full.States {
		t.Error(full, got, walk)
	}
}

// TestLaneScan checks a reader that visits the slots one step at a time.
// Waiting to load one slot it holds that slot's address, so the lanes behind
// it and ahead of it are not alike. Merging them hid this failure.
func TestLaneScan(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		type counter struct{ n atomic.Int64 }
		slots := make([]counter, 2)
		var done atomic.Int64
		for id := range worker(2) {
			s.Go("worker", func(*schedtest.Actor) {
				slots[id].n.Store(1)
				done.Add(1)
			})
		}
		s.Go("reader", func(*schedtest.Actor) {
			last := slots[1].n.Load()
			finished := done.Load()
			if first := slots[0].n.Load(); first+last == 0 && finished == 1 {
				panic("missed a worker")
			}
		})
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "missed a worker") {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{Symmetry: true}); err == nil || !strings.Contains(err.Error(), "actor 2 keeps a reference") {
		t.Fatal(err)
	}
}

type ownSlot struct {
	mu    sync.Mutex
	n     int
	self  *ownSlot
	actor *schedtest.Actor
}

// useOwn refers to the worker's slot across a step in the way kind names.
func useOwn(a *schedtest.Actor, kind string, own *ownSlot) {
	switch kind {
	case "pointer":
		a.Step("keep")
		own.n++
	case "defer":
		own.mu.Lock()
		defer own.mu.Unlock()
		a.Step("keep")
		own.n++
	case "slot":
		own.self = own
		a.Step("keep")
		own.self.n++
	case "actor":
		own.actor = a
		a.Step("keep")
		if own.actor != a {
			panic("lost the actor")
		}
		own.n++
	case "closure":
		add := func() { own.n++ }
		a.Step("keep")
		add()
	}
}

// TestLaneOwnReferences checks that a worker may refer to its own slot from
// its variables, its slot and an object that only it can reach.
func TestLaneOwnReferences(t *testing.T) {
	for _, kind := range []string{"pointer", "defer", "slot", "actor", "closure"} {
		m, err := schedtest.CompileCase(kind, func(s *schedtest.Scenario, kind string) {
			slots := make([]ownSlot, 3)
			for id := range worker(3) {
				s.Go("worker", func(a *schedtest.Actor) { useOwn(a, kind, &slots[id]) })
			}
			schedtest.Lanes(s, 0, slots)
		})
		if err != nil {
			t.Error(kind, err)
			continue
		}
		full := m.Search(t, schedtest.Options{})
		got := m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
		if walk := m.Search(t, schedtest.Options{Symmetry: true}); walk != got || got.States >= full.States {
			t.Error(kind, full, got, walk)
		}
		t.Log(kind, full.States, got.States)
	}
}
