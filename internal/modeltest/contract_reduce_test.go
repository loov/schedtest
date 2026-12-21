package modeltest

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

// checkReductions explores m under every reduction it supports and compares
// each verdict with want. An empty want means every schedule passes.
func checkReductions(t *testing.T, m schedtest.Machine[schedtest.ModelState], want string) {
	t.Helper()
	for _, o := range []schedtest.Options{
		{},
		{Auto: true},
		{Reduction: schedtest.ReductionPartialOrder},
		{Reduction: schedtest.ReductionPartialOrder, Workers: 2},
		{Reduction: schedtest.ReductionDynamicOrder},
		{Reduction: schedtest.ReductionDPOR},
		{Reduction: schedtest.ReductionEntry},
		{Symmetry: true},
	} {
		if strings.HasPrefix(m.Explain(o), "invalid options") {
			continue
		}
		_, err := m.Explore(o)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: want %q, got %v", m.Explain(o), want, err)
		}
	}
}

//schedtest:requires mu.Held()
func needsLock(mu *sync.Mutex) {}

//schedtest:requires !mu.Held()
func needsNoLock(mu *sync.Mutex) {}

//schedtest:requires mu.RHeld()
func needsReadLock(mu *sync.RWMutex) {}

//schedtest:requires mu.Locked()
func needsLocked(mu *sync.Mutex) {}

//schedtest:requires mu.Readers() == 1
func needsReader(mu *sync.RWMutex) {}

//schedtest:requires wg.Count() == 1
func needsCount(wg *sync.WaitGroup) {}

//schedtest:requires !mu.Held()
func needsNoWriteLock(mu *sync.RWMutex) {}

//schedtest:requires !mu.RHeld()
func needsNoReadLock(mu *sync.RWMutex) {}

// foreignRelease takes a lock and lets another actor release it. The holder
// runs check once that actor has set a flag.
func foreignRelease(s *schedtest.Scenario, lock, unlock, check func()) {
	var flag atomic.Bool
	took := make(chan int, 1)
	s.Go("holder", func(*schedtest.Actor) {
		lock()
		took <- 1
		if flag.Load() {
			check()
		}
	})
	s.Go("releaser", func(*schedtest.Actor) {
		<-took
		flag.Store(true)
		unlock()
	})
}

// TestLockStateReductions checks contracts whose outcome depends on whether
// another actor has already released a lock. Each reduction has to try both
// orders of the release and the contract, whichever actor comes first.
func TestLockStateReductions(t *testing.T) {
	for name, tt := range map[string]struct {
		setup func(*schedtest.Scenario)
		want  string
	}{
		"held": {func(s *schedtest.Scenario) {
			var mu sync.Mutex
			took := make(chan int, 1)
			s.Go("holder", func(a *schedtest.Actor) {
				mu.Lock()
				took <- 1
				a.Step("check")
				needsLock(&mu)
			})
			s.Go("releaser", func(a *schedtest.Actor) { <-took; a.Step("release"); mu.Unlock() })
		}, "needsLock requires"},
		"not held": {func(s *schedtest.Scenario) {
			var mu sync.Mutex
			took := make(chan int, 1)
			s.Go("releaser", func(a *schedtest.Actor) { <-took; a.Step("release"); mu.Unlock() })
			s.Go("holder", func(a *schedtest.Actor) {
				mu.Lock()
				took <- 1
				a.Step("wait")
				a.Step("check")
				needsNoLock(&mu)
			})
		}, "needsNoLock requires"},
		"read held": {func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			took := make(chan int, 1)
			s.Go("holder", func(a *schedtest.Actor) {
				mu.RLock()
				took <- 1
				a.Step("check")
				needsReadLock(&mu)
			})
			s.Go("releaser", func(a *schedtest.Actor) { <-took; a.Step("release"); mu.RUnlock() })
		}, "needsReadLock requires"},
		// The order holds only after the release, so a search that runs the
		// release first must still try the acquisition before it.
		"lock order": {func(s *schedtest.Scenario) {
			var l ledger
			var a account
			took := make(chan int, 1)
			s.Go("releaser", func(actor *schedtest.Actor) { <-took; actor.Step("release"); a.mu.Unlock() })
			s.Go("holder", func(actor *schedtest.Actor) {
				a.mu.Lock()
				took <- 1
				actor.Step("wait")
				l.mu.Lock()
			})
		}, "took modeltest.ledger.mu while holding modeltest.account.mu"},
		// The release follows an atomic store without a step in between.
		"not held after a store": {func(s *schedtest.Scenario) {
			var mu sync.Mutex
			foreignRelease(s, mu.Lock, mu.Unlock, func() { needsNoLock(&mu) })
		}, "needsNoLock requires"},
		"not held after a store, deferred": {func(s *schedtest.Scenario) {
			var mu sync.Mutex
			var flag atomic.Bool
			took := make(chan int, 1)
			s.Go("releaser", func(*schedtest.Actor) {
				<-took
				defer mu.Unlock()
				flag.Store(true)
			})
			s.Go("holder", func(*schedtest.Actor) {
				mu.Lock()
				took <- 1
				if flag.Load() {
					needsNoLock(&mu)
				}
			})
		}, "needsNoLock requires"},
		"not write held after a store": {func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			foreignRelease(s, mu.Lock, mu.Unlock, func() { needsNoWriteLock(&mu) })
		}, "needsNoWriteLock requires"},
		"not read held after a store": {func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			foreignRelease(s, mu.RLock, mu.RUnlock, func() { needsNoReadLock(&mu) })
		}, "needsNoReadLock requires"},
		"lock order after a store": {func(s *schedtest.Scenario) {
			var l ledger
			var a account
			foreignRelease(s, a.mu.Lock, a.mu.Unlock, l.mu.Lock)
		}, "took modeltest.ledger.mu while holding modeltest.account.mu"},
		"locked": {func(s *schedtest.Scenario) {
			var mu sync.Mutex
			took := make(chan int, 1)
			s.Go("reader", func(a *schedtest.Actor) { <-took; a.Step("check"); needsLocked(&mu) })
			s.Go("holder", func(a *schedtest.Actor) { mu.Lock(); took <- 1; a.Step("release"); mu.Unlock() })
		}, "needsLocked requires"},
		"readers": {func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			took := make(chan int, 1)
			s.Go("reader", func(a *schedtest.Actor) { <-took; a.Step("check"); needsReader(&mu) })
			s.Go("holder", func(a *schedtest.Actor) { mu.RLock(); took <- 1; a.Step("release"); mu.RUnlock() })
		}, "needsReader requires"},
		"count": {func(s *schedtest.Scenario) {
			var wg sync.WaitGroup
			wg.Add(1)
			s.Go("reader", func(a *schedtest.Actor) { a.Step("check"); needsCount(&wg) })
			s.Go("worker", func(a *schedtest.Actor) { a.Step("done"); wg.Done() })
		}, "needsCount requires"},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := schedtest.Compile(tt.setup)
			if err != nil {
				t.Fatal(err)
			}
			if m.Access == nil {
				t.Fatal("no access sets to reduce with")
			}
			checkReductions(t, m, tt.want)
		})
	}
}

// TestOwnRelease checks that an actor's release of its own lock stays in the
// step of the store before it, although a contract asks for lock holders.
func TestOwnRelease(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		var flag atomic.Bool
		s.Go("", func(*schedtest.Actor) {
			mu.Lock()
			needsLock(&mu)
			flag.Store(true)
			mu.Unlock()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	// The actor starts, takes the lock, and stores and unlocks.
	if st := m.Search(t, schedtest.Options{}); st.Steps != 3 {
		t.Errorf("got %d steps, want 3", st.Steps)
	}
}

type gate struct {
	mu     sync.Mutex
	rw     sync.RWMutex
	seen   sync.Map
	once   sync.Once
	opened atomic.Bool
	done   chan int
}

// quiet reads through every kind of lock and has no effect.
func (g *gate) quiet() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rw.RLock()
	defer g.rw.RUnlock()
	if g.rw.TryLock() {
		g.rw.Unlock()
	}
	g.rw.Lock()
	g.rw.Unlock()
	_, seen := g.seen.Load(1)
	return !seen && (g.opened.Load() || cap(g.done) == 0)
}

// open sets opened before it closes done. The assert must not tie the two
// into one step.
func (g *gate) open() {
	g.opened.Store(true)
	//schedtest:assert g.quiet() && !g.mu.Held() && !g.once.Done()
	close(g.done)
}

// TestContractWithoutEffect compares a scenario with a copy that has no
// contract. The contract holds and calls only code without effect, so every
// search must reach the same verdict.
func TestContractWithoutEffect(t *testing.T) {
	src, err := os.ReadFile("contract_reduce_test.go")
	if err != nil {
		t.Fatal(err)
	}
	plain := strings.Replace(string(src), "\t//schedtest:assert "+"g.quiet()", "\t// g.quiet()", 1)
	if plain == string(src) {
		t.Fatal("assert not found")
	}
	for name, tt := range map[string]struct {
		setup func(*schedtest.Scenario)
		want  string
	}{
		"between": {func(s *schedtest.Scenario) {
			g := &gate{done: make(chan int)}
			s.Go("open", func(*schedtest.Actor) { g.open() })
			s.Go("look", func(a *schedtest.Actor) {
				if g.opened.Load() {
					select {
					case <-g.done:
					default:
						a.Fatal("opened but not done")
					}
				}
			})
		}, "opened but not done"},
		"after": {func(s *schedtest.Scenario) {
			g := &gate{done: make(chan int)}
			s.Go("open", func(*schedtest.Actor) { g.open() })
			s.Go("look", func(a *schedtest.Actor) {
				<-g.done
				if !g.opened.Load() {
					a.Fatal("done but not opened")
				}
			})
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			for _, overlay := range []map[string][]byte{nil, {"contract_reduce_test.go": []byte(plain)}} {
				m, err := schedtest.ModelConfig{Overlay: overlay}.Compile(tt.setup)
				if err != nil {
					t.Fatal(err)
				}
				checkReductions(t, m, tt.want)
			}
		})
	}
}
