package modeltest

import (
	"context"
	"errors"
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
			slots := make([]int, 2)
			for id := range worker(2) {
				count := 0
				var last *int
				s.Go("worker", func(a *schedtest.Actor) {
					count++
					last = &slots[id]
					a.Step("keep")
					*last += count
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
			slots := make([]int, 2)
			parent, stop := context.WithCancel(context.Background())
			for id := range worker(2) {
				ctx, cancel := context.WithTimeout(parent, time.Second)
				s.Go("worker", func(a *schedtest.Actor) {
					defer cancel()
					a.Step("begin")
					<-ctx.Done()
					slots[id]++
				})
			}
			s.Go("stop", func(*schedtest.Actor) { stop() })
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
		if walk.States > full.States {
			t.Error(name, full, walk)
		}
		if name == "channels" {
			continue // Verify rejects the fixed order of the coordinator.
		}
		if got := m.Search(t, schedtest.Options{Symmetry: true, Verify: true}); got != walk {
			t.Error(name, got, walk)
		}
	}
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

// TestLaneListedData checks that symmetry refuses to store a worker's struct
// in shared memory if a table tells whose it is.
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
	_, err = m.Explore(schedtest.Options{Symmetry: true})
	if _, failed := errors.AsType[*schedtest.Failure](err); failed || err == nil || !strings.Contains(err.Error(), "best") {
		t.Fatal(err)
	}
}
