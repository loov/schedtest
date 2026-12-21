package schedtest

import (
	"errors"
	"fmt"
	"maps"
	"math"
)

// verify compares a finite value search with exhaustive execution.
// Backtracking may skip intermediate states, so it only needs to match
// terminal outcomes. The probes replace Check and Terminal, so a lane
// walk never runs here and only the declared swaps are checked.
func (m Machine[Snapshot]) verify(o Options) (Stats, error) {
	o.Verify = false
	// outcomes keeps terminal states separate from the full set of visited states.
	type outcomes struct{ reached, terminal map[Snapshot]bool }
	run := func(opts Options) (outcomes, Stats, error) {
		reached := make(map[Snapshot]bool)
		terminal := make(map[Snapshot]bool)
		probe := m
		probe.Terminal = func(s Snapshot) error {
			terminal[s] = true
			if m.Terminal != nil {
				return m.Terminal(s)
			}
			return nil
		}
		if opts.Reduction != ReductionEntry {
			probe.Check = func(s Snapshot) error {
				reached[s] = true
				if m.Check != nil {
					return m.Check(s)
				}
				return nil
			}
		}
		st, err := probe.Explore(opts)
		return outcomes{reached, terminal}, st, err
	}
	full, _, baseline := run(Options{MaxSteps: o.MaxSteps, Exhaustive: true})
	// A cycle makes the reference run out of steps. Any other failure is
	// real and the reductions must report it too.
	if _, ok := errors.AsType[pathLimit](baseline); ok && m.cyclic(o.MaxSteps) {
		return Stats{}, fmt.Errorf("schedtest: verification requires an acyclic state space")
	}
	var result Stats
	var failure error
	check := func(name string, opts Options) error {
		// Skip reductions the machine cannot run, such as any
		// reduction with transition checks.
		if name != "selected" && m.validate(opts) != nil {
			return nil
		}
		got, st, err := run(opts)
		if name == "selected" {
			result, failure = st, err
		}
		// A configuration error is not a disagreement with the reference.
		if _, ok := errors.AsType[laneError](err); ok {
			return err
		}
		if _, ok := errors.AsType[*planError](err); ok {
			return err
		}
		if baseline != nil {
			if _, ok := errors.AsType[pathLimit](baseline); ok && err == nil {
				// Merging states can cut off a path that is too long
				// for the reference, which then compared nothing.
				return fmt.Errorf("schedtest: exhaustive search needs more than %d steps on a path; raise MaxSteps to verify", o.MaxSteps)
			}
			if err == nil {
				return fmt.Errorf("schedtest: %s missed exhaustive failure: %w", name, baseline)
			}
			// A model can have several bugs, and a wrong reduction can
			// report any of them on a path that does not fail. Only an
			// error without a path, such as a missed goal, has to be the
			// same.
			if f, ok := errors.AsType[*Failure](err); ok {
				if !m.fails(f, o.MaxSteps) {
					return fmt.Errorf("schedtest: %s reported a different failure, which its path does not reproduce without the reduction: %w\nexhaustive: %w", name, err, baseline)
				}
			} else if failureSignature(err) != failureSignature(baseline) {
				return fmt.Errorf("schedtest: %s reported a different failure: %w\nexhaustive: %w", name, err, baseline)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("schedtest: %s failed but exhaustive search passed: %w", name, err)
		}
		var exchange map[Snapshot]Snapshot
		if opts.Symmetry && len(m.exchange) > 0 {
			exchange, err = m.verifyExchange()
			if err != nil {
				return err
			}
		}
		comparableStates := func(states map[Snapshot]bool) map[Snapshot]bool {
			if !opts.Symmetry {
				return states
			}
			keys := make(map[Snapshot]bool)
			for s := range states {
				// For indexed actors, only the independently replayed
				// swaps may identify two states. Applying the key under
				// test here could hide an erroneous merge.
				if v, ok := exchange[s]; ok {
					s = v
				}
				if m.model == nil || m.model.indexed == nil {
					s = m.Canonical(s)
				}
				keys[s] = true
			}
			return keys
		}
		if !maps.Equal(comparableStates(got.terminal), comparableStates(full.terminal)) {
			return fmt.Errorf("schedtest: %s reached different terminal states from exhaustive search", name)
		}
		if opts.Reduction != ReductionDPOR && opts.Reduction != ReductionEntry && !maps.Equal(comparableStates(got.reached), comparableStates(full.reached)) {
			return fmt.Errorf("schedtest: %s reached different states from exhaustive search", name)
		}
		return nil
	}
	if err := check("selected", o); err != nil {
		return result, err
	}
	if o.Reduction == ReductionNone && !o.Symmetry && !o.Compact {
		if err := check("compact", Options{Compact: true, MaxSteps: o.MaxSteps}); err != nil {
			return result, err
		}
		// Only the selected search reports to the callbacks.
		o.Trace = nil
		o.OnCover = nil
		o.Storage = nil
		o.Reduction = ReductionPartialOrder
		if err := check("partial order", o); err != nil {
			return result, err
		}
		o.Reduction = ReductionNone
		if err := check("dynamic order", Options{Reduction: ReductionDynamicOrder, MaxSteps: o.MaxSteps}); err != nil {
			return result, err
		}
		o.Symmetry = true
		if err := check("symmetry", o); err != nil {
			return result, err
		}
	}
	return result, failure
}

// fails reports whether the path of a reduction's failure fails the same
// way without the reduction. It compares any cause, unlike
// Failure.Matches, because a check may return a plain error.
func (m Machine[Snapshot]) fails(f *Failure, maxSteps int) bool {
	open, cause := m.follow(f.Path, new(Stats), new([]Choice), nil)
	if _, ok := errors.AsType[pathLimit](f.Cause); ok {
		return cause == nil && open && len(f.Path) == maxSteps
	}
	return cause != nil && failureSignature(cause) == failureSignature(f.Cause)
}

// cyclic reports whether a merged search reaches a state from itself. Then
// the exhaustive reference cannot finish and would blame the reduction.
func (m Machine[Snapshot]) cyclic(maxSteps int) bool {
	g := &StateGraph{Limit: math.MaxInt}
	m.Check, m.CheckTransition, m.Terminal = nil, nil, nil
	m.Explore(Options{MaxSteps: maxSteps, Graph: g})
	// Remove nodes without incoming edges until only cycles remain.
	in := make([]int, g.states)
	out := make([][]int, g.states)
	for _, e := range g.edges {
		in[e.to]++
		out[e.from] = append(out[e.from], e.to)
	}
	var ready []int
	for n, k := range in {
		if k == 0 {
			ready = append(ready, n)
		}
	}
	removed := 0
	for len(ready) > 0 {
		n := ready[len(ready)-1]
		ready = ready[:len(ready)-1]
		removed++
		for _, to := range out[n] {
			if in[to]--; in[to] == 0 {
				ready = append(ready, to)
			}
		}
	}
	return removed < g.states
}
