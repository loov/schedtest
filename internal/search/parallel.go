package search

import (
	"runtime/debug"
	"sync"
	"sync/atomic"
)

// pool coordinates shared visited state and the first failing path.
type Pool struct {
	wg       sync.WaitGroup
	visited  sync.Mutex
	Stopped  atomic.Bool
	results  sync.Mutex
	Stats    Stats
	Err      error
	Path     []Choice
	Callback callbackKind
}

// Serial traversals can use ordinary loads and stores for visited IDs.
func (p *Pool) visitLock() *sync.Mutex {
	if p == nil {
		return nil
	}
	return &p.visited
}

// parallel runs the root worker and waits for every delegated branch to
// finish.
func (x *traversal[S]) parallel() error {
	p := new(Pool)
	// A nil entry reserves a slot without allocating an unused worker. The
	// root holds one slot and frees it when it returns.
	idle := make(chan *traversal[S], x.opts.Workers)
	for range x.opts.Workers - 1 {
		idle <- nil
	}
	x.idle = idle
	x.pool = p
	if trace := x.opts.Trace; trace != nil {
		var mu sync.Mutex
		x.opts.Trace = func(path []Choice) { mu.Lock(); defer mu.Unlock(); trace(path) }
	}
	// A callback that ends the goroutine must not end the caller while
	// other workers run, so the root needs a goroutine of its own too.
	p.wg.Go(func() {
		defer func() { idle <- nil }()
		x.worker(0, 0)
	})
	p.wg.Wait()
	x.idle = nil
	x.stats = p.Stats
	x.stats.Complete = p.Err == nil
	x.path, x.callback = p.Path, p.Callback
	return p.Err
}

// worker explores one subtree and publishes its counts and any failure,
// also if a callback ends the goroutine. See visit for sleep and done.
func (x *traversal[S]) worker(sleep, done uint64) {
	var err error
	returned := false
	defer func() {
		if !returned {
			err = CallbackExit()
		}
		x.pool.Finish(x.stats, err, x.path, x.callback)
		if err != nil {
			x.path = nil // the pool can keep this path after the worker returns
		}
	}()
	func() {
		defer CatchPanic(&err)
		_, err = x.visit(x.machine.Initial, sleep, done)
	}()
	returned = true
}

// isolatedError returns the callback error or the exit that prevented
// the callback from returning.
func (m *Machine[S]) isolatedError(f func() error) (err error) {
	if exit := m.isolated(func() { err = f() }); exit != nil {
		return exit
	}
	return err
}

// isolated runs f, which calls callbacks of the user. If the search was asked
// for several workers, f runs on a goroutine of its own, and isolated returns an
// error if a callback ends it. The error of f stays with f. A serial search
// runs f on the goroutine of the caller, which ends with the callback.
func (m *Machine[S]) isolated(f func()) (exit error) {
	if !m.bind.isolate {
		f()
		return nil
	}
	var wg sync.WaitGroup
	var panicked any
	wg.Go(func() {
		returned := false
		defer func() {
			if returned {
				return
			}
			if panicked = recover(); panicked == nil {
				exit = CallbackExit()
			}
		}()
		f()
		returned = true
	})
	wg.Wait()
	if panicked != nil {
		panic(panicked) // as without the goroutine
	}
	return exit
}

// CallbackExit describes a callback that called runtime.Goexit, or FailNow or
// SkipNow of a test, which do. Call it in a deferred function, where the stack
// still shows the callback.
func CallbackExit() error {
	const text = "schedtest: a callback exited its goroutine, as FailNow, SkipNow and runtime.Goexit do; return an error or panic instead"
	return &PanicFailure{Raw: Misuse(text), Message: text, stack: string(debug.Stack()), misuse: true, exited: true}
}

// finish adds a worker's totals and asks the other workers to stop on the
// first failure.
func (p *Pool) Finish(stats Stats, err error, path []Choice, callback callbackKind) {
	p.results.Lock()
	defer p.results.Unlock()
	p.Stats.Runs += stats.Runs
	p.Stats.States += stats.States
	p.Stats.Steps += stats.Steps
	if err != nil && p.Err == nil {
		p.Stopped.Store(true)
		p.Err, p.Path, p.Callback = err, path, callback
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
		if x.machine.bind.ForkWalk != nil {
			child.machine = x.machine.bind.ForkWalk(*state)
		} else {
			child.machine.Initial = *state
		}
		p.wg.Go(func() {
			defer func() { child.idle <- child }()
			child.worker(sleep, done)
		})
		return true
	default:
		return false
	}
}
