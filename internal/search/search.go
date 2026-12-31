package search

import (
	"fmt"
	"hash/maphash"
	"runtime"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/loov/schedtest/internal/command"
)

// Search gives setup direct access to the goroutine [Scheduler]. It calls
// setup once per path, starts the actors and fails t on the first error.
// The failure includes the steps that led to it. Use [Test] for the same
// search with a [Scenario].
//
// Create fresh mutable state in setup. Search temporarily sets GOMAXPROCS
// to 1, so run these tests serially. Restoring the old value counts as an
// explicit setting, which turns off the runtime's automatic GOMAXPROCS
// updates for the rest of the process.
func Search(t *testing.T, setup func(*Scheduler), opts Options) Stats {
	t.Helper()
	opts.profileNative()
	stats, err := RunScenario(t, setup, opts)
	ReportRun(t, command.Native, opts, stats, err)
	if err != nil {
		t.Fatal(err)
	}
	return stats
}

// alternative groups the variants of one ready actor or clock advance.
type alternative struct {
	Choice Choice
	Count  int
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
	c := d.choices[d.pick].Choice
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
func SearchPaths(t *testing.T, setup func(*Scheduler), opts Options) (Stats, error) {
	if err := opts.defaults(command.Native); err != nil {
		return Stats{}, err
	}
	if err := ValidateOptions(opts); err != nil {
		return Stats{}, err
	}
	if name := opts.without(onNative); name != "" {
		return Stats{}, fmt.Errorf("schedtest: %s requires a value machine", name)
	}
	if opts.Iterative {
		return opts.iterate(func(o Options) (Stats, error) { return SearchPaths(t, setup, o) })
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
				defer CatchPanic(&err)
				r := &Scheduler{scratch: &scratch}
				// A callback panic still leaves shorter schedules at risk
				// of stranding an actor in a native operation.
				defer func() {
					needsStop = needsStop || r.nativeWait && r.Stop == nil
				}()
				err = x.run(r, opts.MaxSteps, setup)
			})
		}()
		err = Sound(err)
		x.States = len(x.seen)
		// Release large buffers between runs.
		if cap(scratch.buf) > 1<<20 {
			scratch.buf = nil
		}
		if opts.Trace != nil {
			var failed error
			func() {
				defer CatchPanic(&failed)
				opts.Trace(x.choices())
			}()
			if err == nil {
				if p, ok := Find[*PanicFailure](failed); ok {
					p.callback = TraceCallback
				}
				err = failed
				if failed != nil && x.openAtLimit {
					err = PathLimit(opts.MaxSteps)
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
		if Past(deadline) || opts.MaxRuns > 0 && x.Runs >= opts.MaxRuns {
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
		if d.variant+1 < d.choices[d.pick].Count {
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
					return PathLimit(limit)
				}
				return nil
			}
			if x.depth >= limit && len(choices) > 0 {
				return PathLimit(limit)
			}
			want := x.route[x.depth]
			pick := slices.IndexFunc(choices, func(a alternative) bool {
				return a.Choice.Actor == want.Actor && a.Choice.Delay == want.Delay && a.Count > want.Variant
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
			return PathLimit(limit)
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
			x.hits[d.choices[d.pick].Choice]++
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
				h = maphash.Comparable(Seed, [2]uint64{h, uint64(c.Actor)})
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
