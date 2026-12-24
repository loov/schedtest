package schedtest

import (
	"sync"
	"sync/atomic"
)

// pool coordinates shared visited state and the first failing path.
type pool struct {
	wg       sync.WaitGroup
	visited  sync.Mutex
	stopped  atomic.Bool
	results  sync.Mutex
	stats    Stats
	err      error
	path     []Choice
	callback callbackKind
}

// parallel runs the root worker and waits for every delegated branch to
// finish.
func (x *traversal[S]) parallel() error {
	p := new(pool)
	// A nil entry reserves a slot without allocating an unused worker.
	x.idle = make(chan *traversal[S], x.opts.Workers-1)
	for range cap(x.idle) {
		x.idle <- nil
	}
	x.pool = p
	if trace := x.opts.Trace; trace != nil {
		var mu sync.Mutex
		x.opts.Trace = func(path []Choice) { mu.Lock(); defer mu.Unlock(); trace(path) }
	}
	x.worker(0, 0)
	p.wg.Wait()
	x.idle = nil
	x.stats = p.stats
	x.stats.Complete = p.err == nil
	x.path, x.callback = p.path, p.callback
	return p.err
}

// worker explores one subtree and publishes its counts and any failure.
// See visit for sleep and done.
func (x *traversal[S]) worker(sleep, done uint64) {
	p := x.pool
	var err error
	func() {
		defer catchPanic(&err)
		_, err = x.visit(x.machine.Initial, sleep, done)
	}()
	p.finish(x.stats, err, x.path, x.callback)
	if err != nil {
		x.path = nil // the pool can keep this path after the worker returns
	}
}

// finish adds a worker's totals and asks the other workers to stop on the
// first failure.
func (p *pool) finish(stats Stats, err error, path []Choice, callback callbackKind) {
	p.results.Lock()
	defer p.results.Unlock()
	p.stats.Runs += stats.Runs
	p.stats.States += stats.States
	p.stats.Steps += stats.Steps
	if err != nil && p.err == nil {
		p.stopped.Store(true)
		p.err, p.path, p.callback = err, path, callback
	}
}

// fork hands off a subtree if a worker slot is free. Waiting for a slot could
// stall all active workers. See visit for sleep and done.
func (x *traversal[S]) fork(state *S, sleep, done uint64) bool {
	p := x.pool
	select {
	case child := <-x.idle:
		if child == nil {
			child = new(traversal[S])
		}
		path := append(child.path[:0], x.path...)
		*child = *x
		child.path = path
		child.offers = nil
		child.stats = Stats{}
		if x.machine.forkWalk != nil {
			child.machine = x.machine.forkWalk(*state)
		} else {
			child.machine.Initial = *state
		}
		p.wg.Go(func() {
			child.worker(sleep, done)
			child.idle <- child
		})
		return true
	default:
		return false
	}
}
