package modeltest

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// TestLaneReferences checks that symmetry accepts a reference to one lane's
// slot outside that lane. The lane then keeps its place, and other lanes may
// still trade theirs.
func TestLaneReferences(t *testing.T) {
	type node struct {
		slot *int
		next *node
	}
	for name, setup := range map[string]func(*schedtest.Scenario){
		"pointer": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var owner *int
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { owner = &slots[id] })
			}
			s.Lanes(0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = owner })
		},
		"inferred": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var owner *int
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { owner = &slots[id] })
			}
			s.InferLanes(0, 2)
			s.Go("reader", func(*schedtest.Actor) { _ = owner })
		},
		"slice": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var part []int
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { part = slots[id : id+1 : id+1] })
			}
			s.Lanes(0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = part })
		},
		"interface": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var box any
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { box = &slots[id] })
			}
			s.Lanes(0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = box })
		},
		"closure": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var add func()
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { add = func() { slots[id]++ } })
			}
			s.Lanes(0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = add })
		},
		"channel": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			queue := make(chan *int, 2)
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { queue <- &slots[id] })
			}
			s.Lanes(0, slots)
		},
		"allocated": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var list *node
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { list = &node{&slots[id], list} })
			}
			s.Lanes(0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = list })
		},
		"setup object": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var owner *node
			for id := range worker(2) {
				n := &node{slot: &slots[id]}
				s.Go("worker", func(*schedtest.Actor) { owner = n })
			}
			s.Lanes(0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = owner })
		},
		"timer": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { time.AfterFunc(time.Second, func() { slots[id]++ }) })
			}
			s.Lanes(0, slots)
		},
		"other slot": func(s *schedtest.Scenario) {
			slots := make([]node, 2)
			values := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) { slots[id].slot = &values[1-id] })
			}
			s.Lanes(0, slots)
			s.Lanes(0, values)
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
			s.Lanes(0, slots)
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
			s.Lanes(0, slots)
		},
		"neighbour's record": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			recs := []*node{{slot: &slots[0]}, {slot: &slots[1]}}
			next := func(id worker) *node { return recs[1-id] }
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					r := next(id)
					a.Step("keep")
					slots[id] = *r.slot
				})
			}
			s.Lanes(0, slots)
			s.Lanes(0, recs)
		},
		"part of a table": func(s *schedtest.Scenario) {
			slots := make([]int, 3)
			recs := []*node{{slot: &slots[0]}, {slot: &slots[1]}, {slot: &slots[2]}}
			for id := range worker(3) {
				s.Go("worker", func(*schedtest.Actor) { slots[id]++ })
			}
			s.Go("reader", func(*schedtest.Actor) { recs = recs[1:] })
			s.Lanes(0, slots)
		},
		"map entry": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			byName := map[string]*int{"a": &slots[0], "b": &slots[1]}
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { byName["last"] = &slots[id] })
			}
			s.Lanes(0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = byName["last"] })
		},
		"own map": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var last map[string]*int
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { last = map[string]*int{"own": &slots[id]} })
			}
			s.Lanes(0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = last })
		},
		"atomic pointer": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var owner atomic.Pointer[int]
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { owner.Store(&slots[id]) })
			}
			s.Lanes(0, slots)
		},
		"atomic value": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var owner atomic.Value
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { owner.Store(&slots[id]) })
			}
			s.Lanes(0, slots)
		},
		"context value": func(s *schedtest.Scenario) {
			type key struct{}
			slots := make([]int, 2)
			ctx := context.Background()
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { ctx = context.WithValue(ctx, key{}, &slots[id]) })
			}
			s.Lanes(0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = ctx })
		},
		"removed map entry": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			byName := map[string]*int{"a": &slots[0], "b": &slots[1]}
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { slots[id]++ })
			}
			s.Go("reader", func(*schedtest.Actor) { delete(byName, "a") })
			s.Lanes(0, slots)
		},
		"slice variable": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					p := slots[1-id : 2-id : 2-id]
					a.Step("keep")
					p[0]++
				})
			}
			s.Lanes(0, slots)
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
			s.Lanes(0, slots)
		},
		"boxed actor": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var box any
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) { slots[id]++; box = a })
			}
			s.Lanes(0, slots)
			s.Go("reader", func(*schedtest.Actor) { _ = box })
		},
		"other's actor": func(s *schedtest.Scenario) {
			slots := make([]struct{ peer *schedtest.Actor }, 2)
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) { slots[1-id].peer = a })
			}
			s.Lanes(0, slots)
		},
		"other's object": func(s *schedtest.Scenario) {
			slots := make([]node, 2)
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					// The slot of another worker leads here through an
					// object that this worker allocated.
					slots[1-id].next = &node{slot: slots[id].slot}
					slots[id].slot = new(int)
					slots[1-id].next.next = &slots[id]
				})
			}
			s.Lanes(0, slots)
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Error(name, err)
			continue
		}
		full := m.Search(t, schedtest.Options{})
		for _, o := range []schedtest.Options{{Symmetry: true}, {Symmetry: true, Workers: 2}, {Symmetry: true, Verify: true}} {
			got, err := m.Explore(o)
			if err != nil || got.States > full.States {
				t.Errorf("%s %+v: %v %v, full search %v", name, o, got, err, full)
			}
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
		s.Lanes(0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "left the larger one") {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{Symmetry: true}); err == nil || !strings.Contains(err.Error(), "left the larger one") {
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
		s.Lanes(0, slots)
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
			if len(table) != 3 || q.leader == nil || last != index {
				panic("wrong table")
			}
		})
		s.Lanes(0, slots)
		s.Lanes(0, q.recs)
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
		s.Lanes(0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "missed a worker") {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{Symmetry: true}); err == nil || !strings.Contains(err.Error(), "missed a worker") {
		t.Fatal(err)
	}
}

func fired(t *time.Timer) bool {
	select {
	case <-t.C:
		return true
	default:
		return false
	}
}

// TestLaneMarked checks states in which something other than a slot tells the
// workers apart. An actor chooses a worker and keeps its index, or it marks or
// drops something that belongs to it, or setup already made a difference. The
// reader fails if the slot of that worker has a certain value and the others
// have not, so it sees if another worker took its place. The first worker marks
// itself before any has a value, so the search meets every value of a worker
// that it already marked.
func TestLaneMarked(t *testing.T) {
	t.Parallel()
	type record struct {
		slot *int
		mark int
	}
	type entry struct{ slot *int }
	type input struct {
		kind      string
		at, value int
	}
	for _, kind := range []string{"index", "mark", "drop", "field", "link", "weight", "actor", "timer"} {
		for i := range 9 {
			in := input{kind, i / 2, i % 2}
			if i == 8 {
				if in = (input{kind, 0, 2}); kind != "mark" && kind != "field" || raced() {
					break
				}
			}
			m, err := schedtest.CompileCase(in, func(s *schedtest.Scenario, in input) {
				var mu sync.Mutex
				slots := make([]int, 4)
				recs := []*record{{slot: &slots[0]}, {slot: &slots[1]}, {slot: &slots[2]}, {slot: &slots[3]}}
				drops := []*entry{{slot: &slots[0]}, {slot: &slots[1]}, {slot: &slots[2]}, {slot: &slots[3]}}
				table := struct{ each [4]*int }{[4]*int{&slots[0], &slots[1], &slots[2], &slots[3]}}
				links := make([]*int, 4)
				if in.kind == "link" {
					links[(in.at+1)%4], links[(in.at+2)%4] = &slots[in.at], &slots[in.at]
				}
				chosen, done := -1, 0
				var first *int
				begun := false
				var timers []*time.Timer
				// late tells that the other timers fired first. Only one kind has
				// it, since it looks at one position.
				var late func() bool
				if in.kind == "timer" {
					late = func() bool {
						return !fired(timers[in.at]) && fired(timers[(in.at+1)%4]) && slots[in.at] == in.value
					}
				}
				for id := range worker(4) {
					var timer *time.Timer
					if in.kind == "timer" {
						timer = time.NewTimer(time.Second)
						timers = append(timers, timer)
					}
					weight := &laneTally{1}
					if in.kind == "weight" && int(id) == in.at {
						weight.v = 2
					}
					s.Go("worker", func(a *schedtest.Actor) {
						mu.Lock()
						if !begun {
							begun = true
							switch in.kind {
							case "mark":
								for i := range recs {
									if i == int(id) {
										recs[i].mark = 1
									}
								}
							case "drop":
								for i := range drops {
									if i == int(id) {
										drops[i] = nil
									}
								}
							case "field":
								for i := range table.each {
									if i == int(id) {
										table.each[i] = nil
									}
								}
							case "actor":
								first = &slots[id]
							}
						}
						mu.Unlock()
						v := a.Choose("value", 2)
						mu.Lock()
						if weight.v == 2 {
							chosen = v
						}
						if timer == nil && in.kind == "timer" {
							panic("no timer")
						}
						slots[id] = v
						done++
						mu.Unlock()
					})
				}
				s.Go("marker", func(a *schedtest.Actor) {
					i := a.Choose("worker", 4)
					mu.Lock()
					if in.kind == "timer" {
						timers[i].Reset(2 * time.Second)
					}
					held := first
					first = nil
					done += 4
					mu.Unlock()
					if in.kind == "index" || held != nil {
						mu.Lock()
						if held == nil {
							held = &slots[i]
						}
						if done == 8 && slots[0]+slots[1]+slots[2]+slots[3] == 1 && *held == in.value {
							panic("found")
						}
						mu.Unlock()
					}
				})
				s.Go("reader", func(*schedtest.Actor) {
					mu.Lock()
					one := done == 8 && slots[0]+slots[1]+slots[2]+slots[3] == 1
					switch in.kind {
					case "mark":
						for i := range recs {
							if recs[i].mark == 1 && slots[i] == in.value && one {
								panic("found")
							}
						}
					case "drop":
						for i := range drops {
							if drops[i] == nil && slots[i] == in.value && one {
								panic("found")
							}
						}
					case "field":
						for i := range table.each {
							if table.each[i] == nil && slots[i] == in.value && one {
								panic("found")
							}
						}
					case "link":
						for i := range links {
							if links[i] != nil && *links[i] == in.value && one {
								panic("found")
							}
						}
					case "weight":
						if chosen == in.value && one {
							panic("found")
						}
					case "timer":
						if late() && one {
							panic("found")
						}
					}
					mu.Unlock()
				})
				s.Lanes(0, slots)
				s.Lanes(0, links)
			})
			if err != nil {
				t.Fatal(err)
			}
			if i == 8 {
				// No slot has the value 2. The first worker can be any, so a search
				// that merges too much still finds the failures above.
				if got := m.Search(t, schedtest.Options{Symmetry: true}); got.States != 90116 {
					t.Errorf("%s: %d states", kind, got.States)
				}
				continue
			}
			searches := []schedtest.Options{{Symmetry: true, Workers: 2}, {Symmetry: true}, {}}
			if raced() {
				searches = searches[:1] // one worker cannot race
			}
			for _, o := range searches {
				if _, err := m.Explore(o); err == nil || !strings.Contains(err.Error(), "found") {
					t.Errorf("%+v symmetry=%v workers=%d: %v", in, o.Symmetry, o.Workers, err)
				}
			}
			// The reader looks at two timers in two steps.
			if why := m.Explain(schedtest.Options{Symmetry: true}); strings.Contains(why, "no states merge") != (kind == "timer") {
				t.Fatal(in, why)
			}
		}
	}
}

// TestLaneFirstState checks every way to start a search of a program whose
// first state already has a reference to one slot outside its lane.
func TestLaneFirstState(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		slots := make([]int, 2)
		first := &slots[0]
		for id := range worker(2) {
			s.Go("worker", func(*schedtest.Actor) { mu.Lock(); slots[id]++; mu.Unlock() })
		}
		s.Go("reader", func(*schedtest.Actor) {
			mu.Lock()
			if *first == 1 && slots[0]+slots[1] == 1 {
				panic("first alone")
			}
			mu.Unlock()
		})
		s.Lanes(0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, o := range map[string]schedtest.Options{
		"serial":        {},
		"parallel":      {Workers: 2},
		"verify":        {Verify: true},
		"DPOR":          {Reduction: schedtest.ReductionDPOR},
		"partial order": {Reduction: schedtest.ReductionPartialOrder},
	} {
		o.Symmetry = true
		if _, err := m.Explore(o); err == nil || !strings.Contains(err.Error(), "first alone") {
			t.Error(name, err)
		}
	}
}

func readLocked(mu *sync.Mutex, values []int, i int) int {
	mu.Lock()
	defer mu.Unlock()
	return values[i]
}

// TestLaneLockedScan checks readers that visit the slots in one critical
// section each. They keep a value, a position or a copy between the sections.
func TestLaneLockedScan(t *testing.T) {
	for _, kind := range []string{"value", "loop", "call", "helper", "copy"} {
		m, err := schedtest.CompileCase(kind, func(s *schedtest.Scenario, kind string) {
			var mu sync.Mutex
			slots := make([]int, 2)
			done := 0
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					v := a.Choose("value", 2)
					mu.Lock()
					slots[id] = v
					done++
					mu.Unlock()
				})
			}
			read := func(i int) int {
				mu.Lock()
				defer mu.Unlock()
				return slots[i]
			}
			// The scan passed the first slot too early.
			check := func(sum int) {
				if done == 2 && sum == 0 && slots[0] == 1 && slots[1] == 0 {
					panic("missed a value")
				}
			}
			switch kind {
			case "value":
				s.Go("reader", func(*schedtest.Actor) {
					mu.Lock()
					x := slots[0]
					mu.Unlock()
					mu.Lock()
					check(x + slots[1])
					mu.Unlock()
				})
			case "loop":
				s.Go("reader", func(*schedtest.Actor) {
					sum := 0
					for i := range slots {
						mu.Lock()
						sum += slots[i]
						if i == len(slots)-1 {
							check(sum)
						}
						mu.Unlock()
					}
				})
			case "call":
				s.Go("reader", func(*schedtest.Actor) {
					sum := 0
					for i := range slots {
						sum += read(i)
					}
					check(sum)
				})
			case "helper":
				other := make([]int, 2)
				s.Go("reader", func(*schedtest.Actor) {
					x := readLocked(&mu, other, 0)
					check(x + readLocked(&mu, slots, 0) + readLocked(&mu, slots, 1))
				})
			case "copy":
				s.Go("reader", func(*schedtest.Actor) {
					var seen [2]int
					for i := range slots {
						seen[i] = read(i)
					}
					check(seen[0] + seen[1])
				})
			}
			s.Lanes(0, slots)
		})
		if err != nil {
			t.Fatal(kind, err)
		}
		for _, o := range []schedtest.Options{{}, {Symmetry: true}, {Symmetry: true, Workers: 2}} {
			if _, err := m.Explore(o); err == nil || !strings.Contains(err.Error(), "missed a value") {
				t.Errorf("%s symmetry=%v workers=%d: %v", kind, o.Symmetry, o.Workers, err)
			}
		}
		if why := m.Explain(schedtest.Options{Symmetry: true}); !strings.Contains(why, "code may depend on worker order (lanes_refs_test.go:") {
			t.Error(kind, why)
		}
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

var keptSlot int

type slotReader struct{ v int }

func (r *slotReader) take(slots []int) { r.v = slots[0] }

func firstSlot(slots []int) int       { return slots[0] }
func firstSlotTo(p *int, slots []int) { *p = slots[0] }

func sumSlots(slots []int) int {
	sum := 0
	for i := range slots {
		sum += slots[i]
	}
	return sum
}

func visitSlots(mu *sync.Mutex, slots []int, i int) int {
	if i == len(slots) {
		return 0
	}
	mu.Lock()
	v := slots[i]
	mu.Unlock()
	return v<<(1-i) + visitSlots(mu, slots, i+1)
}

// laneRead has a reader that calls read, which looks at the slots, and then
// checks them again in another step.
func laneRead(s *schedtest.Scenario, read func(mu *sync.Mutex, slots []int) int, check func(x int, slots []int) bool) {
	var mu sync.Mutex
	slots := make([]int, 2)
	done := 0
	keptSlot = 0
	for id := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			v := a.Choose("value", 2)
			mu.Lock()
			slots[id] = v
			done++
			mu.Unlock()
		})
	}
	s.Go("reader", func(*schedtest.Actor) {
		x := read(&mu, slots)
		mu.Lock()
		if done == 2 && check(x, slots) {
			panic("missed a value")
		}
		mu.Unlock()
	})
	s.Lanes(0, slots)
}

// slotChanged finds that the first slot got a value after the reader saw none.
func slotChanged(x int, slots []int) bool { return x == 0 && slots[0] == 1 && slots[1] == 0 }

func tooMany(x int, slots []int) bool { return x > 2 || slots[0]+slots[1] > 2 }

// TestLaneKept checks what an actor can keep of the slots over a step. A value
// that depends on the position of a slot, however it travels, keeps states from
// merging. A sum over all slots does not.
func TestLaneKept(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"result": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				mu.Lock()
				x := firstSlot(slots)
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"result by pointer": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				firstSlotTo(&x, slots)
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"method result": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				var r slotReader
				mu.Lock()
				r.take(slots)
				mu.Unlock()
				return r.v
			}, slotChanged)
		},
		"merge": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				if slots[0] == 1 {
					x = 1
				}
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"branch": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				mu.Lock()
				if slots[0] == 1 {
					mu.Unlock()
					return 1
				}
				mu.Unlock()
				return 0
			}, slotChanged)
		},
		"order": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				mu.Lock()
				less := slots[0] < slots[1] || slots[0] > slots[1]
				mu.Unlock()
				if less {
					return 1
				}
				return 0
			}, slotChanged)
		},
		"difference": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				mu.Lock()
				x := slots[0] - 0*slots[1]
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"package variable": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				mu.Lock()
				keptSlot = slots[0]
				mu.Unlock()
				mu.Lock()
				x := keptSlot
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"captured counter": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x, i := 0, 0
				next := func() { i++ }
				for i < 2 {
					mu.Lock()
					if i == 0 {
						x = slots[i]
					}
					mu.Unlock()
					next()
				}
				return x
			}, slotChanged)
		},
		"shrinking slice": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				for rest := slots; len(rest) > 0; rest = rest[1:] {
					mu.Lock()
					x = 2*x + rest[0]
					mu.Unlock()
				}
				return x / 2
			}, slotChanged)
		},
		"recursion": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				return visitSlots(mu, slots, 0) / 2
			}, slotChanged)
		},
		"clone": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				mu.Lock()
				c := slices.Clone(slots)
				mu.Unlock()
				return c[0]
			}, slotChanged)
		},
		"copy of a slice": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				c := make([]int, 2)
				mu.Lock()
				copy(c, slots)
				mu.Unlock()
				return c[0]
			}, slotChanged)
		},
		"map": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				m := map[int]int{}
				mu.Lock()
				for i, v := range slots {
					m[i] = v
				}
				mu.Unlock()
				return m[0]
			}, slotChanged)
		},
		"head": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for _, v := range slots[:1] {
					x += v
				}
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"half": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for i := 0; i < len(slots)/2; i++ {
					x += slots[i]
				}
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"skipped slot": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for i := range slots {
					if i == 1 {
						continue
					}
					x += slots[i]
				}
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"weights": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				weights, x := []int{1, 0}, 0
				mu.Lock()
				for i, v := range slots {
					x += weights[i] * v
				}
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"list": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				var list []int
				mu.Lock()
				for _, v := range slots {
					list = append(list, v)
				}
				mu.Unlock()
				return list[0]
			}, slotChanged)
		},
		"marks": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				marks := make([]bool, 2)
				mu.Lock()
				for i, v := range slots {
					if v == 1 {
						marks[i] = true
					}
				}
				mu.Unlock()
				if marks[0] {
					return 1
				}
				return 0
			}, slotChanged)
		},
		"text": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				text := ""
				mu.Lock()
				for _, v := range slots {
					if v == 1 {
						text += "1"
					} else {
						text += "0"
					}
				}
				mu.Unlock()
				if text[0] == '1' {
					return 1
				}
				return 0
			}, slotChanged)
		},
		"digits in memory": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				mu.Lock()
				for _, v := range slots {
					keptSlot *= 2
					keptSlot += v
				}
				x := keptSlot
				mu.Unlock()
				return x / 2
			}, slotChanged)
		},
		"flag of a position": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for i := range slots {
					if (slots[i] > 0) != (i == 1) {
						x++
					}
				}
				mu.Unlock()
				return x - 1
			}, slotChanged)
		},
		"both of a pair": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 1
				mu.Lock()
				for i := range slots {
					if [2]int{slots[i], i} == [2]int{1, 0} {
						x = 0
					}
				}
				mu.Unlock()
				return 1 - x
			}, slotChanged)
		},
		"count at a position": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for i := range slots {
					if slots[i] > 0 && i == 0 {
						x++
					}
				}
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"recovered loop": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				func() {
					defer func() { _ = recover() }()
					full := 1
					for i := range slots {
						_ = full / slots[i]
						x++
					}
				}()
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"bits": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for i, v := range slots {
					x |= v << i
				}
				mu.Unlock()
				return x & 1
			}, slotChanged)
		},
		"digits": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for _, v := range slots {
					x = 2*x + v
				}
				mu.Unlock()
				return x / 2
			}, slotChanged)
		},
		"even": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for i, v := range slots {
					if i%2 == 0 {
						x += v
					}
				}
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"iterator": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for i, v := range slices.All(slots) {
					if i == 0 {
						x = v
					}
				}
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"position": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 1
				mu.Lock()
				for i, v := range slots {
					if v == 0 {
						x = i
						break
					}
				}
				mu.Unlock()
				return x
			}, slotChanged)
		},
		"count until": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for _, v := range slots {
					if v == 0 {
						break
					}
					x++
				}
				mu.Unlock()
				return x
			}, slotChanged)
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(name, err)
		}
		for _, o := range []schedtest.Options{{}, {Symmetry: true}, {Symmetry: true, Workers: 2}} {
			if _, err := m.Explore(o); err == nil || !strings.Contains(err.Error(), "missed a value") {
				t.Errorf("%s symmetry=%v workers=%d: %v", name, o.Symmetry, o.Workers, err)
			}
		}
		if why := m.Explain(schedtest.Options{Symmetry: true}); !strings.Contains(why, "code may depend on worker order ("+map[bool]string{true: "iter.go:", false: "lanes_refs_test.go:"}[name == "iterator"]) {
			t.Error(name, why)
		}
	}
	for name, setup := range map[string]func(*schedtest.Scenario){
		"sum": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for _, v := range slots {
					x += v
				}
				mu.Unlock()
				return x
			}, tooMany)
		},
		"count": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for _, v := range slots {
					if v == 1 {
						x++
					}
				}
				mu.Unlock()
				return x
			}, tooMany)
		},
		"any": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for _, v := range slots {
					if v == 1 {
						x = 1
						break
					}
				}
				mu.Unlock()
				return x
			}, tooMany)
		},
		"largest": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				x := 0
				mu.Lock()
				for _, v := range slots {
					if v > x {
						x = v
					}
				}
				mu.Unlock()
				return x
			}, tooMany)
		},
		"largest in memory": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				mu.Lock()
				keptSlot = 0
				for _, v := range slots {
					keptSlot = max(keptSlot, v)
				}
				x := keptSlot
				mu.Unlock()
				return x
			}, tooMany)
		},
		"sum in a function": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				mu.Lock()
				x := sumSlots(slots)
				mu.Unlock()
				return x
			}, tooMany)
		},
		"both": func(s *schedtest.Scenario) {
			laneRead(s, func(mu *sync.Mutex, slots []int) int {
				mu.Lock()
				x := slots[0] + slots[1]
				mu.Unlock()
				return x
			}, tooMany)
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(name, err)
		}
		if full, got := m.Search(t, schedtest.Options{}), m.Search(t, schedtest.Options{Symmetry: true, Verify: true}); got.States >= full.States {
			t.Errorf("%s: %d of %d states, %s", name, got.States, full.States, m.Explain(schedtest.Options{Symmetry: true}))
		}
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
			s.Lanes(0, slots)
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

// The first worker to finish stops the scan. Reading the other row first
// panics even though the index into its array is a valid constant.
func TestLaneArrayPointer(t *testing.T) {
	m, err := (schedtest.ModelConfig{MaxInstructions: 10000}).Compile(func(s *schedtest.Scenario) {
		type row struct {
			ready bool
			p     *[1]byte
		}
		rows := make([]row, 2)
		done := 0
		for id := range worker(2) {
			s.Go("worker", func(*schedtest.Actor) {
				rows[id].ready = done == 0
				done++
			})
		}
		s.Go("reader", func(*schedtest.Actor) {
			if done != 2 {
				return
			}
			for i := range rows {
				if rows[i].ready || &rows[i].p[0] == nil {
					break
				}
			}
		})
		s.Lanes(0, rows)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{Schedule: "0,1,2"}); err != nil {
		t.Fatal(err)
	}
	_, want := m.Explore(schedtest.Options{Schedule: "1,0,2"})
	if want == nil || !strings.Contains(want.Error(), "nil pointer dereference") {
		t.Fatalf("reversed workers: %v", want)
	}
	for _, opts := range []schedtest.Options{{}, {Symmetry: true}, {Symmetry: true, Verify: true}} {
		stats, err := m.Explore(opts)
		if mismatch := checkSearch(m, stats, err, want); mismatch != nil {
			t.Error(mismatch)
		}
	}
}
