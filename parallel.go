package schedtest

import (
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
)

// Workers bounds simultaneous value-machine traversals. Machine callbacks
// must be safe to run concurrently. Trace calls are serialized. A positive
// MaxRuns or an explicit schedule keeps the search serial.
func Workers(n int) Option { return func(o *Options) { o.Workers = n } }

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

func (x *traversal[S]) parallel() error {
	p := &pool{slots: make(chan struct{}, min(x.opts.Workers, runtime.GOMAXPROCS(0))-1)}
	x.pool = p
	if trace := x.opts.Trace; trace != nil {
		var mu sync.Mutex
		x.opts.Trace = func(path []Choice) { mu.Lock(); defer mu.Unlock(); trace(path) }
	}
	x.worker(x.machine.Initial, 0)
	p.wg.Wait()
	x.stats = p.stats
	x.stats.Complete = p.err == nil
	x.path, x.tracing = p.path, p.tracing
	return p.err
}

func (x *traversal[S]) worker(state S, sleep uint64) {
	p := x.pool
	var err error
	func() {
		defer catchPanic(&err)
		_, err = x.visit(state, sleep)
	}()
	p.finish(x.stats, err, x.path, x.tracing)
}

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

// Hand off a subtree only when a worker is free. Never block waiting
// for space while holding work another worker might depend on.
func (x *traversal[S]) fork(state S, sleep uint64) bool {
	p := x.pool
	select {
	case p.slots <- struct{}{}:
		child := *x
		child.path = slices.Clone(x.path)
		child.stats = Stats{}
		if x.machine.forkWalk != nil {
			child.machine = x.machine.forkWalk(state)
			state = child.machine.Initial
		}
		p.wg.Go(func() {
			defer func() { <-p.slots }()
			child.worker(state, sleep)
		})
		return true
	default:
		return false
	}
}
