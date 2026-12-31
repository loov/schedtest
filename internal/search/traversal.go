package search

import (
	"fmt"
	"math/bits"
	"slices"
	"time"

	"github.com/loov/schedtest/internal/search/visited"
)

// traversal holds the machine, path and visited state for one search worker.
type traversal[S comparable] struct {
	deadline     time.Time
	storage      *storageBudget
	pool         *Pool
	idle         chan *traversal[S]
	machine      Machine[S]
	opts         Options
	stats        Stats
	copies       visited.Copies[S]
	progressSeen map[S]int // Tarjan positions in place of copies for a serial progress walk
	ids          visited.IDs
	sleeps       map[S]uint64
	// sleepIDs replaces sleeps, indexed by state ID, with ids marking
	// the states seen.
	sleepIDs []uint64
	// sleepAccess holds, by path depth, the accesses of each sleeping or
	// explored actor when the machine records them from real steps.
	sleepAccess [][64]Access
	step        *StepRecord
	// offers stacks the choices on the current DPOR or response path.
	offers []Alternative
	// The sleepers' word sets form a stack.
	reads, writes []int64
	sets          []WordSet
	prefix        []Choice
	path          []Choice
	callback      callbackKind
	progressPanic bool
	counted       bool // reporting a witness from paths already counted and traced
}

// initVisited selects the visited set for this walk. If it borrows a
// table from a compiled machine, the caller must return it after use.
func (x *traversal[S]) initVisited() *visited.Scratch[S] {
	m, opts := &x.machine, &x.opts
	// Only walk, parallel and progress call claim. Replay, DPOR, budgets
	// and compact search keep their own records.
	switch {
	case (opts.Reduction == ReductionPartialOrder || opts.Reduction == ReductionDynamicOrder) && m.bind.StateID != nil && opts.Workers <= 1:
		x.ids = visited.NewIDs()
		x.sleepIDs = []uint64{}
	case opts.Reduction == ReductionPartialOrder || opts.Reduction == ReductionDynamicOrder:
		x.sleeps = make(map[S]uint64, opts.ExpectedStates)
	case opts.Schedule != "" || opts.Reduction == ReductionDPOR || opts.policy() || opts.Compact || m.bind.SeenOnResume != nil:
	case m.bind.StateID != nil && !opts.Exhaustive:
		x.ids = visited.NewIDs()
	case m.Eventually != nil && opts.Workers <= 1:
		x.progressSeen = make(map[S]int, opts.ExpectedStates)
	default:
		if scratch := m.bind.Execution.Scratch(); scratch != nil && opts.Workers <= 1 {
			x.copies = scratch.TakeCopies(opts.ExpectedStates)
			return scratch
		}
		x.copies = visited.NewCopies[S](opts.ExpectedStates)
	}

	return nil
}

// execute runs the requested path or searches for one. Replay collects
// its own witnesses and resolves the labels on the requested path.
func (x *traversal[S]) execute(original *Machine[S], cp *Checkpoint, covered *coverage[S], route []Choice) (*coverage[S], error) {
	var err error
	if route != nil {
		x.stats.Replayed = true
		r := NewReplay(x.machine, x.opts)
		err = original.isolatedError(func() error { return Sound(r.Run(route)) })
		x.progressPanic = r.progressPanic
		x.path, x.stats.Steps, covered = r.Path, len(r.Path), r.covered
		if failed := original.isolatedError(x.finishLast); err == nil {
			err = failed
		} else {
			x.callback = NoCallback // The replay failed before Trace ran.
		}
	} else {
		if covered != nil {
			err = covered.attach(&x.machine, &x.path)
			if err != nil && cp != nil {
				cp.data.Failed = true
			}
		}
		if err == nil {
			if exit := original.isolated(func() { err = Sound(x.run(cp)) }); exit != nil {
				err = exit
			}
		}
	}
	x.stats.States += x.copies.Count() + len(x.sleeps)
	if err == nil && len(x.machine.Responses) > 0 && x.stats.Complete {
		x.counted = true
		err = original.isolatedError(x.responses)
		if err != nil {
			x.stats.Complete = false
		}
	}
	return covered, err
}

func (x *traversal[S]) run(cp *Checkpoint) error {
	switch {
	case x.opts.Reduction == ReductionDPOR:
		return x.dpor()
	case cp != nil:
		return x.budget(cp)
	case x.opts.Compact:
		return x.compact()
	case x.opts.Workers > 1 && x.opts.MaxRuns <= 0:
		if err := x.parallel(); err != nil || !x.stats.Complete || x.machine.Eventually == nil {
			return err
		}
		x.counted = true
		return x.progress(true)
	case x.machine.Eventually != nil:
		return x.progress(false)
	default:
		return x.walk()
	}
}

// walk starts depth-first exploration at the initial state and preserves the
// path on panic.
func (x *traversal[S]) walk() (err error) {
	defer CatchPanic(&err)
	state := x.machine.Initial
	for _, c := range x.prefix {
		if ok, err := x.beginStep(c); !ok {
			return err
		}
		next := x.machine.Resume(state, c)
		if err := x.machine.checkStep(state, c, next); err != nil {
			return err
		}
		x.claim(next, 0)
		state = next
	}
	x.stats.Complete, err = x.visit(state, 0, 0)
	return err
}

// Check before polling the next actor or clock as well as before
// taking a step. An offer can itself fail and finish another path.
func (x *traversal[S]) outOfRuns() bool {
	return x.opts.MaxRuns > 0 && x.stats.Runs >= x.opts.MaxRuns
}

func (x *traversal[S]) exhausted() bool { return x.outOfRuns() || Past(x.deadline) }

// beginStep records the next choice unless a budget stops the search.
// Exceeding the depth limit is an error.
func (x *traversal[S]) beginStep(c Choice) (bool, error) {
	if x.exhausted() {
		return false, nil
	}
	if len(x.path) >= x.opts.MaxSteps {
		return false, PathLimit(x.opts.MaxSteps)
	}
	x.path = append(x.path, c)
	x.stats.Steps++
	return true, nil
}

// finish counts a completed path and gives the trace callback its own copy.
func (x *traversal[S]) finish() {
	x.stats.Runs++
	if x.opts.Trace != nil {
		x.callback = TraceCallback
		x.opts.Trace(slices.Clone(x.path))
		x.callback = NoCallback
	}
}

// finishLast calls finish where no search is left to recover from a panic of
// the trace callback.
func (x *traversal[S]) finishLast() (err error) {
	defer CatchPanic(&err)
	x.finish()
	return nil
}

// visit explores each enabled variant and leaves the path intact on failure. A
// false result without an error means the search stopped early.
//
// done holds actors an earlier visit of the state already explored. They
// are skipped but, unlike sleepers, do not pass on to children.
func (x *traversal[S]) visit(state S, sleep, done uint64) (bool, error) {
	depth := len(x.path)
	reads, writes, sets := len(x.reads), len(x.writes), len(x.sets)
	leaf := true
	// This loop lists the offers like expand, which it repeats rather than
	// calls, because a call per offer costs up to 17 percent of a plain
	// search. The random tests in differential_test.go replay the paths
	// that searches report, which catches the two drifting apart.
	for actor := 0; actor <= x.machine.Actors; actor++ {
		if actor == x.machine.Actors && x.machine.Delay == nil {
			break
		}
		if x.outOfRuns() {
			return false, nil
		}
		var c Choice
		var count int
		if actor == x.machine.Actors {
			d := x.machine.Delay(state)
			if d <= 0 {
				break
			}
			c = Choice{Actor: -1, Delay: d}
			count = 1
		} else {
			c.Actor = actor
			if c.Label, count = x.machine.Offer(state, actor); count < 0 {
				negativeCount(actor)
			}
		}
		if count == 0 {
			continue
		}
		// An enabled actor makes this state an inner node even when
		// symmetry leaves its moves to a representative.
		leaf = false
		if c.Actor >= 0 && x.opts.Symmetry && x.machine.Representative != nil {
			x.callback = reductionCallback
			keep := x.machine.Representative(state, actor)
			x.callback = NoCallback
			if !keep {
				continue
			}
		}
		if (sleep|done)&(1<<actor) != 0 {
			continue
		}
		// With 64 actors the sets have no bit for the clock. It never
		// sleeps, so an earlier visit has explored it.
		if c.Actor < 0 && done != 0 {
			continue
		}
		var independent, probe uint64
		earlier := sleep
		var union Access
		readStart, writeStart := len(x.reads), len(x.writes)
		exact := false
		if x.step != nil {
			for len(x.sleepAccess) <= depth+1 {
				x.sleepAccess = append(x.sleepAccess, [64]Access{})
			}
		} else if x.opts.Reduction == ReductionPartialOrder && c.Actor >= 0 {
			x.callback = reductionCallback
			independent, probe = sleepSet(state, actor, sleep, x.machine.Access)
			x.callback = NoCallback
		} else if x.opts.Reduction == ReductionDynamicOrder {
			probe = sleep
		}
		if x.sleeps != nil || x.sleepIDs != nil {
			sleep |= 1 << actor
		}
		for v := range count {
			if x.pool != nil && x.pool.Stopped.Load() {
				return false, nil
			}
			c.Variant = v
			if ok, err := x.beginStep(c); !ok {
				return false, err
			}
			next := x.machine.Resume(state, c)
			if err := x.machine.checkStep(state, c, next); err != nil {
				return false, err
			}
			// A clock advance can enable several callbacks. Explore it
			// after every prefix and wake all sleeping alternatives.
			child := independent
			if x.step != nil {
				a := x.step.Access
				union.Read |= a.Read
				union.Write |= a.Write
				union.Probe = union.Probe || a.Probe
				union.Unknown = union.Unknown || a.Unknown
				if a.exact != nil {
					exact = true
					x.reads = append(x.reads, a.exact.Reads...)
					x.writes = append(x.writes, a.exact.Writes...)
				}
				child, probe = x.stepSleep(depth, c.Actor, earlier, a, x.step.Moved)
			}
			if probe != 0 {
				kept, ok := x.dynamicSleep(state, next, c, probe)
				if !ok {
					return false, nil
				}
				child |= kept
			}
			key := next
			if x.opts.Symmetry && x.machine.bind.SeenOnResume == nil {
				x.callback = reductionCallback
				key = x.machine.Canonical(next)
				x.callback = NoCallback
			}
			pending, done, known := x.claim(key, child)
			if x.step != nil && !known {
				for e := pending; e != 0; e &= e - 1 {
					i := bits.TrailingZeros64(e)
					// Commuting in this state need not preserve the
					// sleeper's accesses. Probe it again in the child.
					if probe&(1<<i) != 0 {
						x.sleepAccess[depth+1][i] = Access{Probe: true}
					} else {
						x.sleepAccess[depth+1][i] = x.sleepAccess[depth][i]
					}
				}
			}
			if known {
				x.finish()
			} else if x.pool == nil || !x.fork(&next, pending, done) {
				if complete, err := x.visit(next, pending, done); !complete || err != nil {
					return false, err
				}
			}
			if !known && x.machine.bind.Leave != nil {
				x.machine.bind.Leave(next)
			}
			x.path = x.path[:len(x.path)-1]
		}
		// The clock runs last, so nothing follows that could sleep on it.
		if x.step != nil && c.Actor >= 0 {
			if exact {
				union.exact = x.keepWords(readStart, writeStart, count)
			}
			x.sleepAccess[depth][actor] = union
		}
	}
	x.reads, x.writes, x.sets = x.reads[:reads], x.writes[:writes], x.sets[:sets]
	if leaf {
		if x.machine.Terminal != nil {
			if err := x.machine.Terminal(state); err != nil {
				return false, err
			}
		}
		x.finish()
	}
	return true, nil
}

// claim records a visited key and returns the remaining sleep set, the
// actors already explored here, and whether to prune the entire path.
// A machine with seenOnResume decides pruning itself because its
// snapshots name path positions, not states.
func (x *traversal[S]) claim(key S, child uint64) (pending, done uint64, known bool) {
	if seen := x.machine.bind.SeenOnResume; seen != nil {
		known := seen(key)
		if !known {
			x.stats.States++
		}
		return child, 0, known
	}
	if x.sleepIDs != nil {
		id := x.machine.bind.StateID(key)
		if int(id) >= len(x.sleepIDs) {
			x.sleepIDs = append(x.sleepIDs, make([]uint64, int(id)+1-len(x.sleepIDs))...)
		}
		if x.ids.Mark(id, nil) {
			return revisit(&x.sleepIDs[id], child)
		}
		x.stats.States++
		x.sleepIDs[id] = child
		return child, 0, false
	}
	if x.ids.Enabled() {
		known := x.ids.Mark(x.machine.bind.StateID(key), x.pool.visitLock())
		if !known {
			x.stats.States++
		}
		return 0, 0, known
	}
	if x.pool != nil {
		x.pool.visited.Lock()
		defer x.pool.visited.Unlock()
	}
	if x.sleeps != nil {
		if prior, seen := x.sleeps[key]; seen {
			child, done, known = revisit(&prior, child)
			if known {
				return child, 0, true
			}
		}
		x.sleeps[key] = child
		return child, done, false
	}
	if x.progressSeen != nil {
		pos, known := x.progressSeen[key]
		switch {
		case !known:
			x.progressSeen[key] = safetyOnly
		case pos == unclaimedRoot:
			x.progressSeen[key] = 0
		default:
			return 0, 0, true
		}
		x.stats.States++
		return 0, 0, false
	}
	return 0, 0, x.copies.Known(&key) && !x.opts.Exhaustive
}

// revisit handles a state seen before with sleep set *prior. An earlier
// visit may have skipped an actor that can now run. Skip only actors
// that slept on both visits, and explore only those that slept on the
// earlier one (Godefroid's sleep sets with state caching).
func revisit(prior *uint64, child uint64) (pending, done uint64, known bool) {
	child &= *prior
	if child == *prior {
		return child, 0, true
	}
	done = ^*prior
	*prior = child
	return child, done, false
}

// negativeCount reports the misuse of an Offer that returned a negative
// variant count for actor. Callers compare the count themselves, so the
// search pays for a call only on the failing path.
func negativeCount(actor int) {
	panic(Misuse(fmt.Sprintf("schedtest: negative variant count for actor %d", actor)))
}

// pathLimit reports a path that needs more than MaxSteps steps.
type PathLimit int

func (n PathLimit) Error() string { return fmt.Sprintf("path longer than %d steps", int(n)) }
