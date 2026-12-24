package modeltest

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// laneTally is per-worker storage that Lanes does not declare.
type laneTally struct{ v int }

// laneLink is a slot that setup links to another worker's slot.
type laneLink struct {
	v    int
	next *laneLink
}

// TestLaneCapturedFailure checks that symmetry finds failures that depend on
// setup data outside the declared slices, which stays in place when the
// workers trade places.
func TestLaneCapturedFailure(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		// Each worker writes a struct of its own and its slot. The reader
		// needs both to belong to the same worker.
		"struct": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			tallies := []*laneTally{{}, {}}
			done := 0
			for id := range worker(2) {
				own := tallies[id]
				s.Go("worker", func(a *schedtest.Actor) {
					own.v = a.Choose("x", 2)
					slots[id] = a.Choose("y", 2)
					done++
				})
			}
			s.Go("reader", func(a *schedtest.Actor) {
				for range 6 {
					a.Step("later")
				}
				if done == 2 && tallies[0].v == 0 && slots[0] == 1 && tallies[1].v == 1 && slots[1] == 0 {
					panic("wrong pair")
				}
			})
			schedtest.Lanes(s, 0, slots)
		},
		// Two workers leave the ring. The third still leads to one of them.
		"ring": func(s *schedtest.Scenario) {
			slots := make([]laneLink, 3)
			for i := range slots {
				slots[i].next = &slots[(i+1)%3]
			}
			left, ready, done := 0, 0, 0
			for id := range worker(3) {
				s.Go("worker", func(a *schedtest.Actor) {
					if a.Choose("leave", 2) == 0 {
						slots[id].next = nil
						left++
					}
					ready++
					a.Step("write")
					if ready != 3 {
						return
					}
					flip := 0
					if slots[1].next != nil {
						flip = 1
					}
					slots[id].v = (a.Choose("value", 2) + flip) % 2
					done++
				})
			}
			s.Go("reader", func(*schedtest.Actor) {
				if done != 3 || left != 2 || slots[0].v+slots[1].v+slots[2].v != 1 {
					return
				}
				for i := range slots {
					if next := slots[i].next; next != nil && next.v == 1 {
						panic("wrong neighbour")
					}
				}
			})
			schedtest.Lanes(s, 0, slots)
		},
		// A worker reaches its struct through its slot and then drops it.
		"slot data": func(s *schedtest.Scenario) {
			type rec struct {
				own *laneTally
				v   int
			}
			tallies := []*laneTally{{}, {}}
			slots := []rec{{own: tallies[0]}, {own: tallies[1]}}
			done := 0
			for id := range worker(2) {
				s.Go("worker", func(a *schedtest.Actor) {
					slots[id].own.v = a.Choose("x", 2)
					slots[id].v = a.Choose("y", 2)
					slots[id].own = nil
					done++
				})
			}
			s.Go("reader", func(*schedtest.Actor) {
				if done == 2 && tallies[0].v == 0 && slots[0].v == 1 && tallies[1].v == 1 && slots[1].v == 0 {
					panic("wrong pair")
				}
			})
			schedtest.Lanes(s, 0, slots)
		},
		// The struct in shared memory names a worker by its field.
		"leader": func(s *schedtest.Scenario) {
			type peer struct{ id int }
			slots := make([]int, 2)
			var leader *peer
			done := 0
			for id := range worker(2) {
				p := &peer{id: int(id)}
				s.Go("worker", func(a *schedtest.Actor) {
					if leader == nil {
						leader = p
					}
					flip := leader.id
					slots[id] = (a.Choose("value", 2) + flip) % 2
					done++
				})
			}
			s.Go("reader", func(*schedtest.Actor) {
				if done == 2 && slots[leader.id] == 1 && slots[0]+slots[1] == 1 {
					panic("wrong leader")
				}
			})
			schedtest.Lanes(s, 0, slots)
		},
		// Workers with different setup values are not alike.
		"weight": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			weights := []*laneTally{{3}, {5}}
			for id := range worker(2) {
				own := weights[id]
				s.Go("worker", func(a *schedtest.Actor) { slots[id] = own.v * a.Choose("value", 2) })
			}
			s.Go("reader", func(*schedtest.Actor) {
				if slots[0]+slots[1] == weights[1].v {
					panic("wrong weight")
				}
			})
			schedtest.Lanes(s, 0, slots)
		},
		// Each weight equals the worker's index, and one weight counts.
		"numbered weight": func(s *schedtest.Scenario) {
			var mu sync.Mutex
			slots := make([]int, 2)
			done := 0
			for id := range worker(2) {
				own := &laneTally{int(id)}
				s.Go("worker", func(a *schedtest.Actor) {
					mu.Lock()
					done++
					slots[id] = done
					mu.Unlock()
					a.Step("later")
					if own.v == 1 && slots[id] == 1 {
						panic("wrong weight")
					}
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		// The reader holds a pointer to each slot and tells them apart.
		"slot pointers": func(s *schedtest.Scenario) {
			var mu sync.Mutex
			slots := make([]int, 2)
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { mu.Lock(); slots[id]++; mu.Unlock() })
			}
			x, y := &slots[0], &slots[1]
			s.Go("reader", func(a *schedtest.Actor) {
				a.Step("wait")
				mu.Lock()
				if *x == 0 && *y == 1 {
					panic("wrong slot")
				}
				mu.Unlock()
			})
			schedtest.Lanes(s, 0, slots)
		},
		// The reader keeps a worker's struct, but no pointer to its slot.
		"kept": func(s *schedtest.Scenario) {
			tallies := []*laneTally{{}, {}}
			slots := make([]int, 2)
			done := 0
			for id := range worker(2) {
				own := tallies[id]
				s.Go("worker", func(a *schedtest.Actor) {
					_ = own.v
					slots[id] = a.Choose("value", 2)
					done++
				})
			}
			s.Go("reader", func(a *schedtest.Actor) {
				st := tallies[a.Choose("tally", 2)]
				a.Step("later")
				for i := range tallies {
					if tallies[i] == st && done == 2 && slots[i] == 1 && slots[0]+slots[1] == 1 {
						panic("wrong tally")
					}
				}
			})
			schedtest.Lanes(s, 0, slots)
		},
		// Two of three workers share a struct.
		"pair": func(s *schedtest.Scenario) {
			slots := make([]int, 3)
			pair, single := new(laneTally), new(laneTally)
			done := 0
			for id := range worker(3) {
				own := pair
				if id == 0 {
					own = single
				}
				s.Go("worker", func(a *schedtest.Actor) {
					slots[id] = a.Choose("value", 2)
					own.v += slots[id]
					done++
				})
			}
			s.Go("reader", func(*schedtest.Actor) {
				if done == 3 && slots[0] == 0 && slots[1] == 1 && slots[2] == 1 {
					panic("wrong pair")
				}
			})
			schedtest.Lanes(s, 0, slots)
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Error(name, err)
			continue
		}
		for _, o := range []schedtest.Options{{}, {Symmetry: true}, {Symmetry: true, Workers: 2}} {
			if _, err := m.Explore(o); err == nil || !strings.Contains(err.Error(), "wrong") {
				t.Errorf("%s symmetry=%v workers=%d: %v", name, o.Symmetry, o.Workers, err)
			}
		}
	}
}

// TestLaneCapturedData checks that symmetry accepts workers with setup data of
// their own and still merges states.
func TestLaneCapturedData(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"counter": func(s *schedtest.Scenario) {
			slots, total := make([]int, 2), 0
			for id := range worker(2) {
				count := 0
				var last *int
				s.Go("worker", func(a *schedtest.Actor) {
					count++
					last = &slots[id]
					a.Step("keep")
					*last += count
					if total++; total > 2 {
						panic("counted twice")
					}
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"channels": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			start := []chan int{make(chan int), make(chan int)}
			done := []chan struct{}{make(chan struct{}), make(chan struct{})}
			for id := range worker(2) {
				in, out := start[id], done[id]
				s.Go("worker", func(a *schedtest.Actor) {
					a.Step("begin")
					slots[id] = <-in
					close(out)
				})
			}
			s.Go("coordinator", func(*schedtest.Actor) {
				for _, c := range start {
					c <- 1
				}
				for _, c := range done {
					<-c
				}
				if slots[0]+slots[1] != 2 {
					panic("lost a value")
				}
			})
			schedtest.Lanes(s, 0, slots)
		},
		"reply": func(s *schedtest.Scenario) {
			type request struct {
				n     int
				reply chan int
			}
			slots := make([]int, 2)
			queue := make(chan request, 2)
			for id := range worker(2) {
				reply := make(chan int, 1)
				s.Go("worker", func(a *schedtest.Actor) {
					a.Step("begin")
					queue <- request{1, reply}
					slots[id] = <-reply
				})
			}
			s.Go("server", func(*schedtest.Actor) {
				for range 2 {
					r := <-queue
					r.reply <- r.n
				}
			})
			schedtest.Lanes(s, 0, slots)
		},
		"context": func(s *schedtest.Scenario) {
			slots, total := make([]int, 2), 0
			parent, stop := context.WithCancel(context.Background())
			for id := range worker(2) {
				ctx, cancel := context.WithTimeout(parent, time.Second)
				s.Go("worker", func(a *schedtest.Actor) {
					defer cancel()
					a.Step("begin")
					if total++; total > 2 {
						panic("counted twice")
					}
					<-ctx.Done()
					slots[id]++
				})
			}
			s.Go("stop", func(*schedtest.Actor) { stop() })
			schedtest.Lanes(s, 0, slots)
		},
		"request": func(s *schedtest.Scenario) {
			type request struct {
				n   int
				ctx context.Context
			}
			slots := make([]int, 2)
			queue := make(chan request, 2)
			for id := range worker(2) {
				ctx, cancel := context.WithCancel(context.Background())
				s.Go("worker", func(a *schedtest.Actor) {
					queue <- request{1, ctx}
					slots[id]++
					cancel()
				})
			}
			s.Go("server", func(*schedtest.Actor) {
				for range 2 {
					<-queue
				}
			})
			schedtest.Lanes(s, 0, slots)
		},
		"child context": func(s *schedtest.Scenario) {
			slots, total := make([]int, 2), 0
			for id := range worker(2) {
				parent, cancel := context.WithCancel(context.Background())
				s.Go("worker", func(a *schedtest.Actor) {
					ctx, stop := context.WithCancel(parent)
					cancel()
					<-ctx.Done()
					a.Step("done")
					if total++; total > 2 {
						panic("counted twice")
					}
					stop()
					slots[id]++
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"slot addresses": func(s *schedtest.Scenario) {
			var mu sync.Mutex
			slots := make([]int, 2)
			x, y := &slots[0], &slots[1]
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) { mu.Lock(); slots[id]++; mu.Unlock() })
			}
			s.Go("reader", func(*schedtest.Actor) {
				mu.Lock()
				if *x+*y > 2 {
					panic("too many")
				}
				mu.Unlock()
			})
			schedtest.Lanes(s, 0, slots)
		},
		"timers": func(s *schedtest.Scenario) {
			slots, total := make([]int, 2), 0
			timers := make([]*time.Timer, 2)
			for id := range worker(2) {
				timer := time.NewTimer(time.Second)
				timers[id] = timer
				s.Go("worker", func(*schedtest.Actor) {
					if total++; total > 2 {
						panic("counted twice")
					}
					<-timer.C
					slots[id]++
				})
			}
			schedtest.Lanes(s, 0, slots)
		},
		"table": func(s *schedtest.Scenario) {
			slots := make([]int, 2)
			var all []*int
			for id := range worker(2) {
				s.Go("worker", func(*schedtest.Actor) {
					slots[id]++
					all = []*int{&slots[0], &slots[1]}
				})
			}
			s.Go("reader", func(*schedtest.Actor) {
				if all != nil && *all[0]+*all[1] == 0 {
					panic("no value")
				}
			})
			schedtest.Lanes(s, 0, slots)
		},
		"peers": func(s *schedtest.Scenario) {
			var mu sync.Mutex
			slots := make([]int, 2)
			for id := range worker(2) {
				own, other := &slots[id], &slots[1-id]
				s.Go("worker", func(a *schedtest.Actor) {
					a.Step("begin")
					mu.Lock()
					*own = *other + 1
					mu.Unlock()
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
		full := m.Search(t, schedtest.Options{})
		walk := m.Search(t, schedtest.Options{Symmetry: true})
		// The coordinator has a fixed order, and so does a table that a worker
		// builds.
		if ordered := name == "channels" || name == "table"; ordered != (walk.States == full.States) {
			t.Error(name, full, walk, m.Explain(schedtest.Options{Symmetry: true}))
		}
		if name == "channels" {
			continue // Verify rejects the fixed order of the coordinator.
		}
		if got := m.Search(t, schedtest.Options{Symmetry: true, Verify: true}); got != walk {
			t.Error(name, got, walk)
		}
	}
}

// TestLaneLinkedRecords checks that symmetry accepts a ring that links each
// slot to its neighbour's record.
func TestLaneLinkedRecords(t *testing.T) {
	type node struct{ slot *int }
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		values := make([]int, 3)
		recs := []*node{{&values[0]}, {&values[1]}, {&values[2]}}
		next := []*node{recs[1], recs[2], recs[0]}
		for id := range worker(3) {
			s.Go("worker", func(*schedtest.Actor) { values[id]++ })
		}
		schedtest.Lanes(s, 0, values)
		schedtest.Lanes(s, 0, next)
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{Symmetry: true})
}

// TestLaneCapturedMerge checks that workers whose captured data ends up alike
// still trade places once they are done.
func TestLaneCapturedMerge(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 3)
		for id := range worker(3) {
			count := 0
			s.Go("worker", func(a *schedtest.Actor) {
				count++
				slots[id] = a.Choose("value", 2)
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

// TestLaneListedData checks that a worker's struct in shared memory names the
// worker, since a table tells whose it is.
func TestLaneListedData(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		tallies := []*laneTally{{}, {}}
		var best *laneTally
		for id := range worker(2) {
			own := tallies[id]
			s.Go("worker", func(a *schedtest.Actor) {
				slots[id] = a.Choose("value", 2)
				if best == nil {
					best = own
				}
			})
		}
		s.Go("reader", func(*schedtest.Actor) {
			for i := range tallies {
				if tallies[i] == best && slots[i] > 1 {
					panic("unreachable")
				}
			}
		})
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
	m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
}

// A deadline walk has no actor frame. Two simultaneous walks can belong
// to the same shared setup or to the lanes that Verify exchanges.
func TestLaneDeadlineWalks(t *testing.T) {
	for _, private := range []bool{false, true} {
		m, err := schedtest.CompileCase(private, func(s *schedtest.Scenario, private bool) {
			slots := make([]int, 2)
			children := make([]func(), 2)
			for i := range children {
				parent, stop := context.WithTimeout(context.Background(), time.Second)
				child, cancel := context.WithCancel(parent)
				if private {
					s.Go("worker", func(*schedtest.Actor) {
						defer stop()
						defer cancel()
						<-child.Done()
						slots[i]++
					})
				} else {
					children[i] = func() { defer stop(); defer cancel(); <-child.Done() }
					s.Go("worker", func(*schedtest.Actor) { slots[i]++ })
				}
			}
			if !private {
				s.Go("wait", func(*schedtest.Actor) {
					for _, wait := range children {
						wait()
					}
				})
			}
			schedtest.Lanes(s, 0, slots)
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{Verify: true, Symmetry: true}); err != nil {
			t.Errorf("private=%v: %v", private, err)
		}
	}
}
