package modeltest

import (
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/machine"
)

// randomProgram picks three operations for each of two actors. A program
// panics when what its actors saw adds up to bad.
type randomProgram struct {
	ops [2][3]int
	bad int64
}

// randomLocks runs operations on one RWMutex, alone and with a Cond, a Mutex
// or a counter. Every attempt that can fail counts toward bad, so a search
// that skips an order can also miss a failure.
func randomLocks(s *schedtest.Scenario, p randomProgram) {
	var rw sync.RWMutex
	var mu sync.Mutex
	c := sync.NewCond(&rw)
	var n, done atomic.Int64
	var log [2]int64
	for id := range p.ops {
		s.Go("locks", func(*schedtest.Actor) {
			see := func(x int64) { log[id] = log[id]*3 + x }
			for _, op := range p.ops[id] {
				switch op {
				case 0:
					rw.Lock()
					rw.Unlock()
				case 1:
					rw.RLock()
					rw.RUnlock()
				case 2:
					if rw.TryLock() {
						see(1)
						rw.Unlock()
					} else {
						see(2)
					}
				case 3:
					if rw.TryRLock() {
						see(1)
						rw.RUnlock()
					} else {
						see(2)
					}
				case 4:
					rw.Lock()
					n.Add(1)
					rw.Unlock()
				case 5:
					rw.RLock()
					see(n.Load() % 3)
					rw.RUnlock()
				case 6:
					l := rw.RLocker()
					l.Lock()
					l.Unlock()
				case 7:
					rw.Lock()
					c.Signal()
					rw.Unlock()
				case 8:
					rw.Lock()
					c.Wait()
					rw.Unlock()
				case 9:
					mu.Lock()
					rw.RLock()
					mu.Unlock()
					rw.RUnlock()
				case 10:
					rw.Lock()
					mu.Lock()
					rw.Unlock()
					mu.Unlock()
				case 11:
					n.Add(1)
				}
			}
			if done.Add(1) == 2 && (log[0]+3*log[1])%11 == p.bad {
				panic("bad")
			}
		})
	}
}

// randomTimers starts, stops, resets and reads timers that the actor keeps,
// shares or drops.
func randomTimers(s *schedtest.Scenario, p randomProgram) {
	var shared [2]<-chan time.Time
	var timers [2]*time.Timer
	var mu sync.Mutex
	hits := 0
	for id := range p.ops {
		s.Go("timers", func(a *schedtest.Actor) {
			var c <-chan time.Time
			var tm *time.Timer
			for _, op := range p.ops[id] {
				d := time.Duration(op/12+1) * time.Second
				switch op % 12 {
				case 0:
					c = time.After(d)
				case 1:
					if c != nil {
						<-c
						c = nil
					}
				case 2:
					tm = time.NewTimer(d)
				case 3:
					if tm != nil {
						tm.Stop()
					}
				case 4:
					if tm != nil {
						tm.Reset(d)
					}
				case 5:
					time.After(d)
				case 6:
					mu.Lock()
					shared[op/12] = time.After(d)
					mu.Unlock()
				case 7:
					mu.Lock()
					x := shared[op/12]
					mu.Unlock()
					select {
					case <-x:
					default:
					}
				case 8:
					k := c
					time.AfterFunc(d, func() {
						select {
						case <-k:
						default:
						}
					})
				case 9:
					mu.Lock()
					timers[op/12] = time.AfterFunc(d, func() { mu.Lock(); hits++; mu.Unlock() })
					mu.Unlock()
				case 10:
					mu.Lock()
					x := timers[op/12]
					mu.Unlock()
					if x != nil {
						x.Reset(d)
					}
				case 11:
					time.NewTicker(d)
				}
				a.Step("next")
			}
		})
	}
}

// randomRuns is how many random programs of each kind to try.
var randomRuns = 400

// TestRandomReductions compares each order reduction with the full search on
// random programs, and skips a program with too many paths. The full search
// says whether a program fails and, for one that passes, how many states it
// has. Verify would also compare the states
// themselves, but it runs every path and takes too long here.
func TestRandomReductions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*schedtest.Scenario, randomProgram)
		ops   int
	}{
		{"locks", randomLocks, 12},
		{"timers", randomTimers, 24},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failing, passing := 0, 0
			for seed := range uint64(randomRuns) {
				r := rand.New(rand.NewPCG(seed, 7))
				p := randomProgram{bad: r.Int64N(11)}
				for i := range p.ops {
					for j := range p.ops[i] {
						p.ops[i][j] = r.IntN(tc.ops)
					}
				}
				m, err := schedtest.CompileCase(p, tc.setup)
				if err != nil {
					t.Fatal(err)
				}
				full, fail := m.Explore(schedtest.Options{MaxRuns: 1000})
				if fail != nil {
					if e := checkSearch(m, full, fail, fail); e != nil {
						t.Fatalf("%+v full search: %v", p, e)
					}
					failing++
				} else if !full.Complete {
					continue
				} else {
					passing++
				}
				for _, reduction := range []schedtest.Reduction{schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
					got, err := m.Explore(schedtest.Options{Reduction: reduction})
					if e := checkSearch(m, got, err, fail); e != nil {
						t.Errorf("%+v, reduction %d: %v", p, reduction, e)
					} else if err == nil && reduction != schedtest.ReductionDPOR && got.States != full.States {
						t.Errorf("%+v, reduction %d: want %d states, got %d", p, reduction, full.States, got.States)
					}
				}
			}
			if passing < randomRuns/4 {
				t.Errorf("only %d of %d programs pass a full search, %d fail", passing, randomRuns, failing)
			}
			t.Log(failing, "fail,", passing, "pass")
		})
	}
}

func TestCheckSearch(t *testing.T) {
	m := machine.Machine[schedtest.ModelState]{
		Actors: 1,
		Offer:  func(s schedtest.ModelState, _ int) (string, int) { return "step", 1 },
		Resume: func(s schedtest.ModelState, _ schedtest.Choice) schedtest.ModelState { return s + 1 },
		Check: func(s schedtest.ModelState) error {
			if s != 0 {
				return schedtest.Violation("bad")
			}
			return nil
		},
	}
	stats, err := m.Explore(schedtest.Options{})
	if err == nil {
		t.Fatal("missing failure")
	}
	complete := schedtest.Stats{Complete: true}
	if e := checkSearch(m, complete, nil, nil); e != nil {
		t.Error(e)
	}
	if e := checkSearch(m, stats, err, err); e != nil {
		t.Error(e)
	}
	root := m
	root.Offer = func(schedtest.ModelState, int) (string, int) { return "", 0 }
	root.Terminal = func(schedtest.ModelState) error { return schedtest.Deadlock(0) }
	if stats, failure := root.Explore(schedtest.Options{}); failure == nil {
		t.Error("missing root deadlock")
	} else if err := checkSearch(root, stats, failure, failure); err != nil {
		t.Error(err)
	}
	other := &schedtest.Failure{Cause: schedtest.Deadlock(0), Path: []schedtest.Choice{{Actor: 0}}}
	for _, tc := range []struct {
		name      string
		err, want error
	}{
		{"incomplete", nil, nil},
		{"limitation", schedtest.Limitation("bad"), err},
		{"different failure", err, other},
		{"wrong witness", other, other},
		{"missing witness", &schedtest.Failure{Cause: other.Cause}, other},
	} {
		if checkSearch(m, schedtest.Stats{}, tc.err, tc.want) == nil {
			t.Errorf("accepted %s", tc.name)
		}
	}
}
