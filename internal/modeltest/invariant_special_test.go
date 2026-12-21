package modeltest

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// gadgets holds one of each type that the model keeps in one word, between
// fields that are not zero. The Go struct of some of them holds a mutex.
//
//schedtest:invariant g.n <= g.limit
type gadgets struct {
	mu      sync.Mutex
	a       int
	once    sync.Once
	b       int
	onces   [2]sync.Once
	c       int
	wg      sync.WaitGroup
	d       int
	table   sync.Map
	e       int
	cond    sync.Cond
	f       int
	value   atomic.Value
	g       int
	count   atomic.Int64
	h       int
	pointer atomic.Pointer[int]
	i       int
	at      time.Time
	j       int
	timer   *time.Timer
	k       int
	ctx     context.Context
	n       int
	limit   int
}

// fill gives every plain field a value, so a word mistaken for a mutex
// looks held.
func (g *gadgets) fill() {
	g.a, g.b, g.c, g.d, g.e, g.f, g.g, g.h, g.i, g.j, g.k, g.limit = 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1
}

type gadgetBox struct {
	first sync.Once
	pad   int
	inner gadgets
}

// set writes n under the lock, and passes over the limit on the way.
func (g *gadgets) set(n int) {
	g.mu.Lock()
	g.n = 5
	runtime.Gosched()
	g.n = n
	g.mu.Unlock()
}

// TestTypeInvariantSpecial checks an invariant next to synchronization types
// that take one word in the model and more in Go.
func TestTypeInvariantSpecial(t *testing.T) {
	const broken = "gadgets invariant g.n <= g.limit"
	checkRun(t, func(s *schedtest.Scenario) {
		g := &gadgets{}
		g.fill()
		s.Go("a", func(*schedtest.Actor) { g.set(1) })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		g := &gadgets{}
		g.fill()
		s.Go("a", func(*schedtest.Actor) { g.set(2) })
	}, broken)
	checkRun(t, func(s *schedtest.Scenario) {
		b := &gadgetBox{pad: 1}
		b.inner.fill()
		s.Go("a", func(*schedtest.Actor) { b.inner.set(1) })
	}, "")
	checkRun(t, func(s *schedtest.Scenario) {
		b := &gadgetBox{pad: 1}
		b.inner.fill()
		s.Go("a", func(*schedtest.Actor) { b.inner.set(2) })
	}, broken)
}

// drawer has a helper that wants the lock held. Its invariant calls the
// helper, although nobody holds the lock then.
//
//schedtest:invariant d.valid()
type drawer struct {
	mu sync.Mutex
	n  int
}

//schedtest:requires d.mu.Held()
func (d *drawer) valid() bool { return d.n >= 0 }

type shared struct {
	rw sync.RWMutex
	n  int
}

//schedtest:requires s.rw.RHeld() || s.rw.Held()
func (s *shared) read() int { return s.n }

// TestInvariantHeld reports a question about the current actor that reaches
// an invariant through the contract of a helper, and answers it for an
// actor.
func TestInvariantHeld(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		d := &drawer{}
		s.Go("a", func(*schedtest.Actor) { d.mu.Lock(); d.valid(); d.mu.Unlock() })
	})
	if want := "an invariant has no current actor to ask Held about"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("want %q, got %v", want, err)
	}
	checkRun(t, func(s *schedtest.Scenario) {
		d := &shared{}
		s.Invariant(func() bool { return d.read() >= 0 })
		s.Go("a", func(*schedtest.Actor) { d.rw.RLock(); d.read(); d.rw.RUnlock() })
	}, "an invariant has no current actor to ask RHeld about")
	checkRun(t, func(s *schedtest.Scenario) {
		d := &shared{}
		s.Go("a", func(*schedtest.Actor) { d.rw.RLock(); d.read(); d.rw.RUnlock() })
	}, "")
}
