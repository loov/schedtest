package schedtest

import (
	"fmt"
	"maps"
	"sync"
	"testing"
	"time"
)

// limitState is the state of a machine whose first and last three actors run.
type limitState struct {
	Done [6]bool
	Last int // last writer
	Tick int
}

// limitMachine has actors that all write one cell, so every order
// matters, at the lowest and highest indexes.
func limitMachine(actors int, clock, exact bool) Machine[limitState] {
	slot := func(i int) int {
		switch {
		case i < 3:
			return i
		case i >= actors-3:
			return i - actors + 6
		}
		return -1
	}
	m := Machine[limitState]{Actors: actors,
		Offer: func(s limitState, i int) (string, int) {
			if n := slot(i); n >= 0 && !s.Done[n] {
				return "write", 1
			}
			return "", 0
		},
		Resume: func(s limitState, c Choice) limitState {
			if c.Actor < 0 {
				s.Tick, s.Last = s.Tick+1, 0
				return s
			}
			s.Done[slot(c.Actor)], s.Last = true, slot(c.Actor)+1
			return s
		},
		Access: func(s limitState, i int) Access {
			if slot(i) < 0 {
				return Access{}
			}
			return Access{Write: 1}
		},
	}
	if clock {
		m.Delay = func(s limitState) time.Duration { return time.Duration(max(0, 2-s.Tick)) }
	}
	if exact {
		recordSteps(&m, func(_ limitState, c Choice) Access {
			return Access{exact: &wordSet{writes: []int64{0}}, Unknown: c.Actor < 0}
		})
	}
	return m
}

// recordSteps makes partial order use the accesses of the steps it runs, as
// the model does.
func recordSteps[S comparable](m *Machine[S], access func(S, Choice) Access) {
	m.recordResume = func(m Machine[S], rec *stepRecord) func(S, Choice) S {
		return func(s S, c Choice) S {
			rec.access = access(s, c)
			return m.Resume(s, c)
		}
	}
}

// TestActorLimit checks every reduction just below, at and above the 64
// actors that fit in a sleep set. A reduction has to reach every terminal
// state or reject the machine.
func TestActorLimit(t *testing.T) {
	terminals := func(m Machine[limitState], opts Options) (map[limitState]bool, error) {
		seen := map[limitState]bool{}
		m.Terminal = func(s limitState) error { seen[s] = true; return nil }
		_, err := m.Explore(opts)
		return seen, err
	}
	for _, actors := range []int{63, 64, 65} {
		for _, clock := range []bool{false, true} {
			want, err := terminals(limitMachine(actors, clock, false), Options{})
			if err != nil {
				t.Fatal(err)
			}
			for _, tt := range []struct {
				name      string
				reduction Reduction
				exact     bool
			}{
				{"declared partial order", ReductionPartialOrder, false},
				{"recorded partial order", ReductionPartialOrder, true},
				{"dynamic order", ReductionDynamicOrder, false},
				{"DPOR", ReductionDPOR, false},
			} {
				t.Run(fmt.Sprintf("%s/%d/clock=%v", tt.name, actors, clock), func(t *testing.T) {
					m := limitMachine(actors, clock, tt.exact)
					opts := Options{Reduction: tt.reduction}
					if clock && tt.reduction == ReductionDPOR {
						if m.validate(opts) == nil {
							t.Fatal("DPOR accepted a clock without ClockAccess")
						}
						m.ClockAccess = func(limitState) Access { return Access{Write: 1} }
					}
					limit := 64
					if clock && tt.reduction == ReductionDPOR {
						limit-- // the clock takes a slot
					}
					if rejected := m.validate(opts) != nil; rejected != (actors > limit) {
						t.Fatal("rejected:", rejected)
					} else if rejected {
						return
					}
					got, err := terminals(m, opts)
					if err != nil || !maps.Equal(got, want) {
						t.Fatalf("reached %d of %d terminal states: %v", len(got), len(want), err)
					}
				})
			}
		}
	}
}

// TestRecordingStandsAside checks that partial order records the steps of
// an interpreted machine only while the caller keeps the callbacks that the
// recording stands in for. A machine compiled from the same scenario has
// callbacks with the same code that capture another model.
func TestRecordingStandsAside(t *testing.T) {
	setup := func(s *Scenario, step int) {
		x := make([]int, 3)
		for i := range x {
			s.Go("add", func(a *Actor) { a.Step("add"); x[i] += step })
		}
	}
	compile := func(step int) Machine[ModelState] {
		m, err := CompileCase(step, setup)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m, other := compile(1), compile(2)
	reduced := Options{Reduction: ReductionPartialOrder}
	full := m.Search(t, Options{})
	records := false
	record := m.recordResume
	m.recordResume = func(current Machine[ModelState], rec *stepRecord) func(ModelState, Choice) ModelState {
		resume := record(current, rec)
		records = resume != nil
		return resume
	}
	if st := m.Search(t, reduced); !records || st.Steps >= full.Steps {
		t.Error("ordinary search does not record:", st, full)
	}

	// State IDs belong to one machine, so ignore what the other machine's
	// callbacks make of them.
	edited := m
	edited.Offer = other.Offer
	if edited.Explore(reduced); records {
		t.Error("recorded with a replaced Offer")
	}
	edited, records = m, true
	edited.Resume = other.Resume
	if edited.Explore(reduced); records {
		t.Error("recorded with a replaced Resume")
	}
	edited, records = m, true
	edited.Access = func(ModelState, int) Access { return Access{Unknown: true} }
	if st := edited.Search(t, reduced); records || st.Steps != full.Steps {
		t.Error("ignored a replaced Access:", st, full)
	}
}

// TestRevisitSkipsExplored checks that partial order runs each choice of a
// state once, even if a later visit has fewer sleeping actors. A repeated
// step costs time without changing the states a search reaches. With 64
// actors the actor sets have no bit for the clock.
func TestRevisitSkipsExplored(t *testing.T) {
	type step struct {
		state  randomState
		choice Choice
	}
	for seed := range uint64(100) {
		p := newRandomProgram(seed)
		if p.probes {
			continue // a probe runs steps in both orders
		}
		for _, tt := range []struct {
			workers, actors int
			ids             bool
		}{{1, 3, false}, {1, 3, true}, {3, 3, false}, {1, 64, false}} {
			var mu sync.Mutex
			steps := map[step]int{}
			m := p.machine()
			if tt.ids {
				ids := map[randomState]uint32{}
				m.stateID = func(s randomState) uint32 {
					if _, ok := ids[s]; !ok {
						ids[s] = uint32(len(ids))
					}
					return ids[s]
				}
			}
			resume, offer, access := m.Resume, m.Offer, m.Access
			m.Actors = tt.actors
			m.Offer = func(s randomState, i int) (string, int) {
				if i >= 3 {
					return "", 0
				}
				return offer(s, i)
			}
			m.Access = func(s randomState, i int) Access {
				if i >= 3 {
					return Access{}
				}
				return access(s, i)
			}
			m.Resume = func(s randomState, c Choice) randomState {
				mu.Lock()
				defer mu.Unlock()
				steps[step{s, c}]++
				return resume(s, c)
			}
			if _, err := m.Explore(Options{Reduction: ReductionPartialOrder, Workers: tt.workers}); err != nil {
				t.Fatal(err)
			}
			for at, n := range steps {
				// The initial state counts as new when a step returns to it.
				if n > 1 && at.state != m.Initial {
					t.Fatalf("seed %d, %+v: ran %v from %+v %d times", seed, tt, at.choice, at.state, n)
				}
			}
		}
	}
}

// A step reuses one scratch buffer across variants. A sleeper must
// remember every variant's words, even when they arrive out of order.
func TestVariantWords(t *testing.T) {
	var rec stepRecord
	var read, write [1]int64
	rec.access.exact = &wordSet{read[:], write[:]}
	x := traversal[int]{step: &rec, sleeps: map[int]uint64{}, opts: Options{MaxSteps: 2}}
	x.machine = Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s == 0 {
				return "pick", 64
			}
			return "", 0
		},
		Resume: func(s int, c Choice) int { read[0], write[0] = int64(63-c.Variant), int64(c.Variant%4); return 1 },
	}
	n := testing.AllocsPerRun(5, func() {
		clear(x.sleeps)
		if err := x.walk(); err != nil {
			t.Fatal(err)
		}
		words := x.sleepAccess[0][0].exact
		if len(words.reads) != 64 || len(words.writes) != 4 {
			t.Fatal(words)
		}
		for _, list := range [][]int64{words.reads, words.writes} {
			for i, v := range list {
				if int64(i) != v {
					t.Fatal(list)
				}
			}
		}
	})
	if n >= 64 {
		t.Fatalf("%.0f allocations for 64 variants", n)
	}
}

func leaveReader[T ~int](mu *sync.RWMutex, count T) {
	for range count {
		mu.RLock()
	}
	whileRead(mu)
}

// A reader that exits becomes anonymous. A parked RUnlock loses one
// choice even though the number of readers does not change.
func TestReaderExitAccess(t *testing.T) {
	for _, shared := range []bool{false, true} {
		m, err := (ModelConfig{SharedMemory: shared}).Compile(func(s *Scenario) {
			var a, b sync.RWMutex
			a.RLock()
			b.RLock()
			s.Go("reader", func(actor *Actor) {
				leaveReader(&a, 2)
				leaveReader(&b, 1)
				actor.Step("held")
			})
			s.Go("first", func(*Actor) { a.RUnlock() })
			s.Go("second", func(*Actor) { defer b.RUnlock() })
			s.Go("other", func(*Actor) {})
		})
		if err != nil {
			t.Fatal(err)
		}
		s := m.Initial
		park := func(actor, variants int, gate string) Choice {
			t.Helper()
			for range 20 {
				label, n := m.Offer(s, actor)
				c := Choice{Actor: actor, Label: label}
				if label == gate && n == variants {
					return c
				}
				if n != 1 {
					t.Fatal(shared, actor, label, n)
				}
				s = m.Resume(s, c)
			}
			t.Fatal("did not reach", gate)
			return Choice{}
		}
		exit := park(0, 1, "held")
		first := park(1, 2, "RWMutex.RUnlock")
		second := park(2, 2, "RWMutex.RUnlock")
		record := func(c Choice) Access {
			rec := new(stepRecord)
			m.recordResume(m, rec)(s, c)
			return rec.access
		}
		before := m.Access(s, 0)
		after := m.Resume(s, exit)
		for _, c := range []Choice{first, second} {
			if _, n := m.Offer(after, c.Actor); n != 1 {
				t.Fatal("still named", c.Actor, n)
			}
			release := m.Access(s, c.Actor)
			if before.Write&release.Read == 0 {
				t.Fatal("missing ownership conflict", shared, c.Actor, before, release)
			}
			// SharedMemory uses public access sets for sleep sets.
			if !shared && record(exit).independent(record(c)) {
				t.Fatal("missing recorded ownership conflict", c.Actor)
			}
		}
		if !before.independent(m.Access(s, 3)) {
			t.Fatal("unrelated actor conflicts with exit")
		}
		for _, r := range []Reduction{ReductionNone, ReductionEntry, ReductionPartialOrder, ReductionDynamicOrder, ReductionDPOR} {
			if got, err := m.Explore(Options{Reduction: r, Verify: true}); err != nil || !got.Complete {
				t.Fatal(shared, r, got, err)
			}
		}
	}
}
