// Package schedtest finds concurrency bugs by trying different orders
// in which goroutines can run. When a test fails, it prints a schedule
// you can replay with go test.
//
// Call [Run] once in a top-level test. Inside its callback, use [Check]
// with an empty [Options] value. Create shared state in the [Scenario]
// setup function. Register one caller with [Scenario.Go] or several with
// [Scenario.Group]. Each caller is an actor. Use [Scenario.Invariant]
// to say what must hold after each step.
//
// Run builds a test binary with compiled scenarios. Actors can switch at
// operations such as locking a mutex or receiving from a channel. Use
// [Compile] inside the callback to explore one machine several times.
// For benchmarks, put setup and the measured loop inside [RunBenchmark].
//
// Use [CheckCase] to vary inputs. Use [Test] to run real goroutines
// and mark scheduling points with [Actor.Step] and [Actor.Choose].
// Go decides the order of goroutines that wake together inside a step.
//
// Keep setup and choices deterministic so failures replay. See the
// [guides and examples] for a walkthrough and the supported Go subset.
//
// [guides and examples]: https://github.com/loov/schedtest/tree/main/docs
package schedtest

import (
	"fmt"
	"hash/maphash"
	"runtime"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/loov/schedtest/internal/command"
)

// StorageStats estimates retained payload in bytes. It excludes map
// overhead, allocator rounding and temporary search stacks.
type StorageStats struct {
	Snapshots   int64 // interned program data and saved images
	Orbits      int64 // symmetry keys and visited bitmaps
	Transitions int64 // cached steps
}

// Reduction selects how a value search skips equivalent orderings.
// Options.Symmetry can also be used with DPOR and indexed partial order.
type Reduction uint8

const (
	// ReductionNone leaves order reduction off unless Auto selects it.
	ReductionNone Reduction = iota
	// ReductionPartialOrder uses the machine's declared access sets.
	ReductionPartialOrder
	// ReductionDynamicOrder compares both orders of a pair of steps.
	// Resume must have no side effects outside its return value.
	ReductionDynamicOrder
	// ReductionDPOR backtracks on conflicts. Access must include disabled
	// actors' guard reads, every variant and reads by safety checks. DPOR
	// treats Access.Probe as Unknown, so probed steps always backtrack.
	ReductionDPOR
	// ReductionEntry runs independent actor starts first in a safety
	// search. If an input changes, the search retries without it.
	ReductionEntry
)

// Options controls the search. By default a path may take up to 1000 steps.
// The test fails if the path needs another step.
type Options struct {
	// Stutter permits indefinite waiting when no fair action is enabled.
	Stutter bool
	// OnCover receives the first witness for each Scenario.Cover predicate.
	// It requires at least one.
	OnCover         func(Witness)
	Storage         func(StorageStats)  // called at the end of searches with storage accounting
	Graph           *StateGraph         // optional serial value search graph
	Auto            bool                // let the machine select a search mode
	Reduction       Reduction           // how to prune independent orderings
	Exact           bool                // native: compare encoded snapshots
	Audit           bool                // native: check state keys without pruning; value: check Compact rollback
	Profile         *Profile            // native: count work across runs
	Iterative       bool                // try each bound from zero through PreemptionBound
	TimeLimit       time.Duration       // wall-clock budget between steps or paths
	Seed            int64               // shuffle choices, zero for registration order
	Coverage        bool                // try less frequent actor, label and variant combinations first
	PreemptionBound *int                // maximum switches away from a runnable actor, nil for no limit
	Checkpoint      *Checkpoint         // save or resume a serial value search
	FairActions     []Action            // each continuously enabled action must run
	WeakFair        bool                // require continuously ready actors to run
	Compact         bool                // use the mutation journal
	Rescan          bool                // in Compact mode, ignore Touch and rescan each written array
	ExpectedStates  int                 // initial size of the visited table
	Verify          bool                // compare reductions with exhaustive search
	Workers         int                 // parallel traversals up to GOMAXPROCS, requires concurrency-safe callbacks; serial when MaxRuns is set
	Symmetry        bool                // use Machine.Canonical for visited states
	Schedule        string              // run only these choices; a value machine then ignores search strategy and budgets
	Exhaustive      bool                // disable state merging
	MaxBytes        int64               // limit for what StorageBytes reports, zero for no limit
	MaxRuns         int                 // maximum paths to try, zero for no limit
	MaxSteps        int                 // maximum steps per path, default 1000
	Trace           func(path []Choice) // called after each path
}

const defaultMaxSteps = 1000

// defaults applies the step limit and replay flag when the caller leaves them
// unset.
func (o *Options) defaults(scheduling command.Scheduling) error {
	if o.MaxSteps == 0 {
		o.MaxSteps = defaultMaxSteps
	}
	if o.Schedule == "" {
		o.Schedule = flagSchedule()
		if o.Schedule != "" && replayFile != nil {
			if err := replayFile.CheckScheduling(scheduling); err != nil {
				return fmt.Errorf("schedtest: %w", err)
			}
		}
	}
	return nil
}

// Stats counts work across all paths, including steps repeated during replay.
type Stats struct {
	Runs, Steps int
	// States counts distinct states reached, including under Exhaustive.
	// ReductionDPOR counts expanded states except the initial state,
	// even when a cycle returns to it.
	// Value replay keeps no visited table and reports zero. A preemption
	// bound adds the last actor to the value search key. Native searches
	// count snapshots alone, including during replay with Scheduler.State.
	// Iterative reports the largest count in a single pass. If a later
	// pass stops early, it may have visited a different set of states.
	States   int
	Complete bool // false for a limited, failed or single-schedule run
	// BoundComplete means every path within the requested preemption
	// bound was checked. Complete can still be false if the bound cut paths.
	BoundComplete bool
	Replayed      bool // a schedule was requested explicitly or via -schedtest.replay
	// SymmetryDropped tells why the search did not use Options.Symmetry, or
	// repeated its work without it, or, with Complete false, why it may not
	// rely on it. The actors can differ in something that no check reads, so
	// it does not mean that the program is wrong.
	SymmetryDropped string
}

// Search calls setup once per path, starts the actors and fails t on the
// first error. The failure includes the steps that led to it.
//
// Create fresh mutable state in setup. Search temporarily sets GOMAXPROCS
// to 1, so run these tests serially. Restoring the old value counts as an
// explicit setting, which turns off the runtime's automatic GOMAXPROCS
// updates for the rest of the process.
func Search(t *testing.T, setup func(*Scheduler), opts Options) Stats {
	t.Helper()
	opts.profileNative()
	stats, err := runScenario(t, setup, opts)
	reportRun(t, command.Native, opts, stats, err)
	if err != nil {
		t.Fatal(err)
	}
	return stats
}

// alternative groups the variants of one ready actor or clock advance.
type alternative struct {
	choice Choice
	count  int
}

// decision records the choices at one depth. Explicit replay only needs
// the requested choice, since it never backtracks.
type decision struct {
	choices       []alternative
	pick, variant int
	hash          uint64
}

// selected returns the actor choice with its current variant.
func (d decision) selected() Choice {
	c := d.choices[d.pick].choice
	c.Variant += d.variant
	return c
}

// A crossRunError depends on a previous run that replay would skip.
type crossRunError struct{ error }

// explorer keeps the replay prefix, visited snapshots and search counters
// across native runs.
type explorer struct {
	audit *observations
	opts  Options
	hits  map[Choice]int
	cut   bool
	Stats
	route       []Choice
	sites       []sourceSite
	exhaustive  bool
	seen        map[uint64]bool
	costs       map[uint64]int
	path        []decision
	depth       int
	openAtLimit bool // a merged path that replay would stop at MaxSteps
	scratch     []alternative
}

// search starts a fresh synctest bubble for each path and returns the first
// failure.
func search(t *testing.T, setup func(*Scheduler), opts Options) (Stats, error) {
	if err := opts.defaults(command.Native); err != nil {
		return Stats{}, err
	}
	if err := opts.validate(); err != nil {
		return Stats{}, err
	}
	if name := opts.without(onNative); name != "" {
		return Stats{}, fmt.Errorf("schedtest: %s requires a value machine", name)
	}
	if opts.Iterative {
		return opts.iterate(func(o Options) (Stats, error) { return search(t, setup, o) })
	}
	deadline := opts.deadline()
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	route, parseErr := parseSchedule(opts.Schedule)
	if parseErr != nil {
		return Stats{}, parseErr
	}
	var scratch State
	scratch.profile = opts.Profile
	scratch.audit = opts.Audit
	if opts.Exact || opts.Audit {
		scratch.ids = &exactIDs{ids: map[string]uint64{}}
	}
	var needsStop bool
	x := explorer{opts: opts, hits: map[Choice]int{}, route: route, exhaustive: route != nil || opts.Exhaustive, seen: make(map[uint64]bool, opts.ExpectedStates)}
	x.Replayed = route != nil
	if opts.PreemptionBound != nil {
		x.costs = make(map[uint64]int)
	}
	if opts.Audit {
		x.exhaustive = true
		x.audit = &observations{map[uint64]observation[[]alternative]{}, map[edgeKey]observation[uint64]{}}
	}
	for {
		if opts.Profile != nil {
			opts.Profile.Setups++
		}
		x.Runs++
		x.depth = 0
		x.openAtLimit = false
		x.sites = x.sites[:0]
		var err error
		func() {
			// synctest panics if goroutines outlive the path. Keep the
			// path's own failure, or report the leak with the schedule.
			defer func() {
				if v := recover(); v != nil && err == nil {
					err = fmt.Errorf("goroutines still blocked after the path ended; unblock them in Scheduler.Stop: %v", v)
				}
			}()
			synctest.Test(t, func(t *testing.T) {
				defer catchPanic(&err)
				r := &Scheduler{scratch: &scratch}
				// A callback panic still leaves shorter schedules at risk
				// of stranding an actor in a native operation.
				defer func() {
					needsStop = needsStop || r.nativeWait && r.Stop == nil
				}()
				err = x.run(r, opts.MaxSteps, setup)
			})
		}()
		err = sound(err)
		x.States = len(x.seen)
		// Release large buffers between runs.
		if cap(scratch.buf) > 1<<20 {
			scratch.buf = nil
		}
		if opts.Trace != nil {
			var failed error
			func() {
				defer catchPanic(&failed)
				opts.Trace(x.choices())
			}()
			if err == nil {
				if p, ok := find[*panicFailure](failed); ok {
					p.callback = traceCallback
				}
				err = failed
				if failed != nil && x.openAtLimit {
					err = pathLimit(opts.MaxSteps)
				}
			}
		}
		if err != nil {
			path := x.choices()
			f := &Failure{native: true, needsStop: needsStop, Run: x.Runs, Cause: err, Path: path, requested: route, nativeAudit: opts.Audit}
			if len(route) > opts.MaxSteps {
				f.requestLimit = opts.MaxSteps
			}
			if opts.PreemptionBound != nil {
				f.nativeBound = new(*opts.PreemptionBound)
			}
			for i, c := range path {
				var site sourceSite
				if i < len(x.sites) {
					site = x.sites[i]
				}
				f.Events = append(f.Events, Event{Step: i + 1, Choice: c, Site: site.String()})
			}
			f.formatDetails()
			return x.Stats, f
		}
		if route != nil {
			return x.Stats, nil
		}
		if !x.next() {
			x.Complete = !x.cut
			x.BoundComplete = opts.PreemptionBound != nil
			return x.Stats, nil
		}
		if past(deadline) || opts.MaxRuns > 0 && x.Runs >= opts.MaxRuns {
			return x.Stats, nil
		}
	}
}

// choices gives Trace and the failure report independent copies of the path.
func (x *explorer) choices() []Choice {
	path := make([]Choice, x.depth)
	for i, d := range x.path[:x.depth] {
		path[i] = d.selected()
	}
	return path
}

// next advances the last decision with an untried alternative. The next run
// replays all earlier decisions.
func (x *explorer) next() bool {
	for len(x.path) > 0 {
		d := &x.path[len(x.path)-1]
		if d.variant+1 < d.choices[d.pick].count {
			d.variant++
			return true
		}
		if d.pick+1 < len(d.choices) {
			d.variant = 0
			d.pick++
			return true
		}
		x.path = x.path[:len(x.path)-1]
	}
	return false
}

// run replays the saved decisions and extends one path until it finishes,
// repeats a state or reaches a bound.
func (x *explorer) run(r *Scheduler, limit int, setup func(*Scheduler)) (err error) {
	defer func() {
		r.stop()
		if err == nil {
			err = r.failure
		}
		for i, a := range r.actors {
			if err == nil && a.failure != nil {
				err = fmt.Errorf("actor %d: %w", i, a.failure)
			}
		}
	}()
	setup(r)
	r.started = true
	if r.Nudge != nil && r.State == nil {
		return fmt.Errorf("schedtest: Scheduler.Nudge requires Scheduler.State to detect progress")
	}
	r.start()
	if r.failure != nil {
		return r.failure
	}
	r.pending = r.progress != nil && !r.progress()
	type pendingState struct {
		hash       uint64
		last, used int
	}
	var pending map[pendingState]int
	if r.pending && r.State != nil {
		pending = map[pendingState]int{{hash: r.hash(), last: -1}: 0}
	}
	var prior uint64
	if x.audit != nil {
		if r.State == nil {
			return fmt.Errorf("schedtest: native audit requires Scheduler.State")
		}
		prior = r.hash()
	}
	var replay []alternative
	if x.route != nil {
		replay = make([]alternative, min(len(x.route), limit))
		x.path = make([]decision, 0, len(replay))
	}
	used := 0
	var key uint64
	idle := make(map[uint64]bool)
	for {
		choices := r.choices(x.scratch[:0])
		x.scratch = choices
		if x.audit != nil {
			if err := x.audit.observe(x.Runs, prior, choices); err != nil {
				return err
			}
		}
		if x.route == nil && x.opts.budgeted() {
			choices = x.bounded(choices, used, key)
		}
		if x.route != nil {
			if x.depth == len(x.route) {
				switch {
				case len(choices) == 0:
					return r.terminal(x.depth == 0)
				case x.depth == limit:
					return pathLimit(limit)
				}
				return nil
			}
			if x.depth >= limit && len(choices) > 0 {
				return pathLimit(limit)
			}
			want := x.route[x.depth]
			pick := slices.IndexFunc(choices, func(a alternative) bool {
				return a.choice.Actor == want.Actor && a.choice.Delay == want.Delay && a.count > want.Variant
			})
			if pick < 0 {
				return unavailable(x.depth, want)
			}
			replay[x.depth] = choices[pick]
			x.path = append(x.path, decision{choices: replay[x.depth : x.depth+1], variant: want.Variant})
		} else if x.depth < len(x.path) {
			if prev := x.path[x.depth].choices; !slices.Equal(prev, choices) {
				return crossRunError{fmt.Errorf("replay diverged at step %d: offered %v, previously %v", x.depth+1, choices, prev)}
			}
		} else if len(choices) == 0 {
			return r.terminal(x.depth == 0)
		} else if x.depth >= limit {
			return pathLimit(limit)
		} else {
			// Reuse the choice buffer of the previous branch at this depth.
			if len(x.path) == cap(x.path) {
				x.path = append(x.path, decision{})
			} else {
				x.path = x.path[:x.depth+1]
			}
			d := &x.path[x.depth]
			*d = decision{choices: append(d.choices[:0], choices...)}
		}
		d := &x.path[x.depth]
		c := d.selected()
		if x.opts.Seed != 0 {
			key = mixChoice(key, c)
		}
		if x.opts.PreemptionBound != nil && x.depth != 0 {
			last := x.path[x.depth-1].selected().Actor
			if c.Actor != last && preemptible(choices, last) {
				used++
			}
		}
		// Earlier decisions were counted on the run that first took them.
		if x.opts.Coverage && x.depth == len(x.path)-1 {
			x.hits[d.choices[d.pick].choice]++
		}
		if c.Actor >= 0 && r.actors[c.Actor].name != "" {
			for len(x.sites) <= x.depth {
				x.sites = append(x.sites, sourceSite{})
			}
			a := r.actors[c.Actor]
			x.sites[x.depth] = sourceSite{a.name, a.site}
		}
		// Include the state that started a time-only cycle. Otherwise
		// pruning could hide a timer returning directly to that state.
		if c.Actor < 0 && len(choices) == 1 && len(idle) == 0 && r.State != nil {
			idle[r.hash()] = true
		}
		x.depth++
		x.Steps++
		if x.opts.Profile != nil && x.depth < len(x.path) {
			x.opts.Profile.Replayed++
		}
		if err := r.advance(c); err != nil {
			return err
		}
		if r.State == nil {
			continue
		}

		var h uint64
		if r.Nudge != nil {
			h, err = r.nudge()
			if err != nil {
				return err
			}
		}
		if r.Nudge == nil || r.WakeState != nil {
			// A waiter may have updated scratch included in the search key.
			h = r.hash()
		}
		if x.audit != nil {
			if err := x.audit.transition(x.Runs, prior, c, h); err != nil {
				return err
			}
			prior = h
		}
		if r.pending {
			// Count pending states without letting them prune a path
			// on which the condition has already held.
			if _, seen := x.seen[h]; !seen {
				x.seen[h] = false
			}
			// A cycle must be repeatable with the remaining budget.
			state := pendingState{hash: h, last: -1}
			if x.opts.PreemptionBound != nil {
				state.last, state.used = c.Actor, used
			}
			if start, ok := pending[state]; ok {
				return ProgressError{start}
			}
			pending[state] = x.depth
		}
		switch {
		case c.Actor >= 0 || len(choices) > 1:
			clear(idle)
		case idle[h]:
			return fmt.Errorf("livelock: only time can advance and the state repeats")
		default:
			idle[h] = true
		}
		// The last saved decision selects a new alternative. Only
		// earlier steps must match the previous run.
		if x.depth < len(x.path) {
			if d.hash != h {
				return crossRunError{fmt.Errorf("replay diverged after step %d: state changed", x.depth)}
			}
			continue
		}
		d.hash = h
		if r.pending {
			continue
		}
		// Record the state even when it cannot prune, so States counts
		// distinct states as the value machine does.
		known := x.seen[h]
		x.seen[h] = true
		if x.opts.PreemptionBound != nil {
			if r.scratch.ids != nil {
				s := r.scratch
				s.reset()
				s.Uint64(h)
				s.Int(c.Actor)
				h = s.digest()
			} else {
				h = maphash.Comparable(seed, [2]uint64{h, uint64(c.Actor)})
			}
			if dominated(x.costs, h, used) && !x.exhaustive {
				break
			}
			continue
		}
		if !x.exhaustive && known {
			break
		}
	}
	// A merged state ends this search path successfully. If Trace
	// panics, report the path limit first as a replay would.
	x.openAtLimit = x.opts.Trace != nil && x.depth == limit && len(r.choices(x.scratch[:0])) > 0
	return nil
}
