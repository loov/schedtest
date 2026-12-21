package schedtest

import (
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
)

// pool coordinates worker slots, shared visited state and the first failing
// path.
type pool struct {
	slots   chan struct{}
	wg      sync.WaitGroup
	visited sync.Mutex
	stopped atomic.Bool
	results sync.Mutex
	stats   Stats
	err     error
	path    []Choice
	tracing bool
}

// parallel runs the root worker and waits for every delegated branch to
// finish.
func (x *traversal[S]) parallel() error {
	p := &pool{slots: make(chan struct{}, min(x.opts.Workers, runtime.GOMAXPROCS(0))-1)}
	x.pool = p
	if trace := x.opts.Trace; trace != nil {
		var mu sync.Mutex
		x.opts.Trace = func(path []Choice) { mu.Lock(); defer mu.Unlock(); trace(path) }
	}
	x.worker(x.machine.Initial, 0, 0)
	p.wg.Wait()
	x.stats = p.stats
	x.stats.Complete = p.err == nil
	x.path, x.tracing = p.path, p.tracing
	return p.err
}

// worker explores one subtree and publishes its counts and any failure.
// See visit for sleep and done.
func (x *traversal[S]) worker(state S, sleep, done uint64) {
	p := x.pool
	var err error
	func() {
		defer catchPanic(&err)
		_, err = x.visit(state, sleep, done)
	}()
	p.finish(x.stats, err, x.path, x.tracing)
}

// finish adds a worker's totals and asks the other workers to stop on the
// first failure.
func (p *pool) finish(stats Stats, err error, path []Choice, tracing bool) {
	p.results.Lock()
	defer p.results.Unlock()
	p.stats.Runs += stats.Runs
	p.stats.States += stats.States
	p.stats.Steps += stats.Steps
	if err != nil && p.err == nil {
		p.stopped.Store(true)
		p.err, p.path, p.tracing = err, path, tracing
	}
}

// fork hands off a subtree if a worker slot is free. Waiting for a slot could
// stall all active workers. See visit for sleep and done.
func (x *traversal[S]) fork(state S, sleep, done uint64) bool {
	p := x.pool
	select {
	case p.slots <- struct{}{}:
		child := *x
		child.path = slices.Clone(x.path)
		child.offers = nil
		child.stats = Stats{}
		if x.machine.forkWalk != nil {
			child.machine = x.machine.forkWalk(state)
			state = child.machine.Initial
		}
		p.wg.Go(func() {
			defer func() { <-p.slots }()
			child.worker(state, sleep, done)
		})
		return true
	default:
		return false
	}
}
