package native

import (
	"cmp"
	"fmt"
	"hash/maphash"
	"runtime"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/search"
)

// Search gives setup direct access to the goroutine [Scheduler]. It calls
// setup once per path, starts the actors and fails t on the first error.
// The failure includes the steps that led to it.
//
// Create fresh mutable state in setup. Search temporarily sets GOMAXPROCS
// to 1, so run these tests serially. Restoring the old value counts as an
// explicit setting, which turns off the runtime's automatic GOMAXPROCS
// updates for the rest of the process.
func Search(t *testing.T, setup func(*Scheduler), opts Options) Stats {
	t.Helper()
	search.ProfileNative(&opts)
	stats, err := ExploreScheduler(t, setup, opts)
	search.ReportRun(t, command.Native, opts, stats, err)
	if err != nil {
		t.Fatal(err)
	}
	return stats
}

// decision records the choices at one depth. Explicit replay only needs
// the requested choice, since it never backtracks.
type decision struct {
	choices       []search.Alternative
	pick, variant int
	hash          uint64
}

// selected returns the actor choice with its current variant.
func (d decision) selected() Choice {
	c := d.choices[d.pick].Choice
	c.Variant += d.variant
	return c
}

// explorer keeps the replay prefix, visited snapshots and search counters
// across native runs.
type explorer struct {
	audit *observations
	opts  Options
	hits  map[Choice]int
	cut   bool
	Stats
	route       []Choice
	sites       []search.SourceSite
	exhaustive  bool
	seen        map[uint64]bool
	costs       map[uint64]int
	path        []decision
	depth       int
	beforeClock bool // taking the snapshot before a clock-only run
	openAtLimit bool // a merged path that replay would stop at MaxSteps
	scratch     []search.Alternative
}

// search starts a fresh synctest bubble for each path and returns the first
// failure.
func searchPaths(t *testing.T, setup func(*Scheduler), opts Options) (Stats, error) {
	if err := search.PrepareNative(&opts); err != nil {
		return Stats{}, err
	}
	if opts.Iterative {
		return search.Iterate(opts, func(o Options) (Stats, error) { return searchPaths(t, setup, o) })
	}
	deadline := search.Deadline(opts)
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	route, parseErr := search.ParseSchedule(opts.Schedule)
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
		x.audit = &observations{map[uint64]observation[[]search.Alternative]{}, map[edgeKey]observation[uint64]{}}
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
				defer search.CatchPanic(&err)
				r := &Scheduler{scratch: &scratch}
				// A callback panic still leaves shorter schedules at risk
				// of stranding an actor in a native operation.
				defer func() {
					needsStop = needsStop || r.nativeWait && r.Stop == nil
				}()
				err = x.run(r, opts.MaxSteps, setup)
			})
		}()
		err = search.Sound(err)
		x.States = len(x.seen)
		// Release large buffers between runs.
		if cap(scratch.key.Bytes) > 1<<20 {
			scratch.key.Bytes = nil
		}
		if opts.Trace != nil {
			var failed error
			func() {
				defer search.CatchPanic(&failed)
				opts.Trace(x.choices())
			}()
			if err == nil {
				search.MarkTrace(failed)
				err = failed
			}
		}
		if err != nil {
			if x.openAtLimit {
				// Replay hits the limit before either cleanup or Trace.
				err = PathLimit(opts.MaxSteps)
			}
			path := x.choices()
			if route == nil && x.beforeClock {
				// A replay of path alone ends before the snapshot.
				route = append(path, x.path[x.depth].selected())
			}
			f := search.NewNativeFailure(x.Runs, err, path, route, x.sites, needsStop, opts)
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
		if search.Past(deadline) || opts.MaxRuns > 0 && x.Runs >= opts.MaxRuns {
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
	r.pending = r.Progress != nil && !r.Progress()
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
	var replay []search.Alternative
	if x.route != nil {
		replay = make([]search.Alternative, min(len(x.route), limit))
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
		if x.route == nil && search.Budgeted(x.opts) {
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
			pick := slices.IndexFunc(choices, func(a search.Alternative) bool {
				return a.Choice.Actor == want.Actor && a.Choice.Delay == want.Delay && a.Count > want.Variant
			})
			if pick < 0 {
				return search.Unavailable(x.depth, want)
			}
			replay[x.depth] = choices[pick]
			x.path = append(x.path, decision{choices: replay[x.depth : x.depth+1], variant: want.Variant})
		} else if x.depth < len(x.path) {
			if prev := x.path[x.depth].choices; !slices.Equal(prev, choices) {
				return search.CrossRunError{Cause: fmt.Errorf("replay diverged at step %d: offered %v, previously %v", x.depth+1, choices, prev)}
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
			key = search.MixChoice(key, c)
		}
		if x.opts.PreemptionBound != nil && x.depth != 0 {
			last := x.path[x.depth-1].selected().Actor
			if c.Actor != last && search.Preemptible(choices, last) {
				used++
			}
		}
		// Earlier decisions were counted on the run that first took them.
		if x.opts.Coverage && x.depth == len(x.path)-1 {
			x.hits[d.choices[d.pick].Choice]++
		}
		if c.Actor >= 0 && r.actors[c.Actor].name != "" {
			for len(x.sites) <= x.depth {
				x.sites = append(x.sites, search.SourceSite{})
			}
			a := r.actors[c.Actor]
			x.sites[x.depth] = search.SourceSite{Name: a.name, PC: a.site}
		}
		// Include the state that started a time-only cycle. Otherwise
		// pruning could hide a timer returning directly to that state.
		if c.Actor < 0 && len(choices) == 1 && len(idle) == 0 && r.State != nil {
			x.beforeClock = true
			idle[r.hash()] = true
			x.beforeClock = false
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
				return ProgressError{CycleStart: start}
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
				return search.CrossRunError{Cause: fmt.Errorf("replay diverged after step %d: state changed", x.depth)}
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
				s.key.Reset()
				s.Uint64(h)
				s.Int(c.Actor)
				h = s.digest()
			} else {
				h = maphash.Comparable(search.Seed, [2]uint64{h, uint64(c.Actor)})
			}
			if search.Dominated(x.costs, h, used) && !x.exhaustive {
				break
			}
			continue
		}
		if !x.exhaustive && known {
			break
		}
	}
	// A merge ends a successful path. Save the pre-cleanup state
	// in case a later failure needs to replay this prefix.
	x.openAtLimit = x.depth == limit && len(r.choices(x.scratch[:0])) > 0
	return nil
}

// bounded removes switches beyond the bound and preserves the earlier choice
// order during replay.
func (x *explorer) bounded(choices []search.Alternative, used int, key uint64) []search.Alternative {
	if x.depth != 0 && x.opts.PreemptionBound != nil && used == *x.opts.PreemptionBound {
		last := x.path[x.depth-1].selected().Actor
		if search.Preemptible(choices, last) && len(choices) > 1 {
			x.cut = true
			choices = slices.DeleteFunc(choices, func(a search.Alternative) bool { return a.Choice.Actor != last })
		}
	}
	// The original order depends on coverage counts, which may have
	// changed since the first visit. Check the offers before expanding
	// variants so replay can use the saved slice directly.
	if x.opts.Coverage && x.depth < len(x.path) {
		prior := x.path[x.depth].choices
		if sameOffers(choices, prior) {
			return prior
		}
	}
	choices = search.Variants(x.opts, choices)
	search.Order(x.opts, choices, key, x.hits)
	return choices
}

// sameOffers compares Scheduler.choices with a permutation of its expanded
// variants. Each actor occurs once in raw, in increasing order with
// the clock (-1) last. Each expanded choice in prior is unique.
func sameOffers(raw, prior []search.Alternative) bool {
	n := 0
	for _, a := range raw {
		if a.Count > search.MaxSpread {
			n++
		} else {
			n += a.Count
		}
	}
	if n != len(prior) {
		return false
	}
	for _, a := range prior {
		i, ok := slices.BinarySearchFunc(raw, a.Choice.Actor, func(b search.Alternative, id int) int { return cmp.Compare(uint(b.Choice.Actor), uint(id)) })
		if !ok {
			return false
		}
		b := raw[i]
		if b.Count <= search.MaxSpread {
			if a.Choice.Variant >= b.Count {
				return false
			}
			b.Choice.Variant = a.Choice.Variant
			b.Count = 1
		}
		if a != b {
			return false
		}
	}
	return true
}

// ExploreScheduler runs native paths and retries shorter schedules when a failure
// can be reproduced safely.
func ExploreScheduler(t *testing.T, setup func(*Scheduler), o Options) (Stats, error) {
	stats, err := searchPaths(t, setup, o)
	if f, ok := search.Find[*Failure](err); ok {
		search.MinimizeNative(f, func(path []Choice) *Failure {
			if len(path) == 0 {
				return nil
			}
			// Keep options that change what a replay reports. Callbacks,
			// budgets and search strategy do not apply to one schedule.
			retry := search.ReplayNativeOptions(o)
			retry.Schedule = Schedule(path)
			_, err := searchPaths(t, setup, retry)
			failed, _ := search.Find[*Failure](err)
			return failed
		})
	}
	return stats, err
}
