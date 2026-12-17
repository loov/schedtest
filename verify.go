package schedtest

import (
	"fmt"
	"maps"
)

// verify compares a finite value search with exhaustive execution.
// Backtracking may skip intermediate states, so it only needs to match
// terminal outcomes.
func (m Machine[Snapshot]) verify(o Options) (Stats, error) {
	if o.MaxRuns > 0 || o.Exhaustive || o.Schedule != "" || o.Workers > 1 {
		return Stats{}, fmt.Errorf("schedtest: verification requires an unlimited serial value search")
	}
	o.Verify = false
	// outcomes keeps terminal states separate from the full set of visited states.
	type outcomes struct{ reached, terminal map[Snapshot]bool }
	run := func(opts Options) (outcomes, Stats, error) {
		reached := make(map[Snapshot]bool)
		terminal := make(map[Snapshot]bool)
		copy := m
		copy.Terminal = func(s Snapshot) error {
			terminal[s] = true
			if m.Terminal != nil {
				return m.Terminal(s)
			}
			return nil
		}
		if opts.Reduction != ReductionEntry {
			copy.Check = func(s Snapshot) error {
				reached[s] = true
				if m.Check != nil {
					return m.Check(s)
				}
				return nil
			}
		}
		st, err := copy.Explore(opts)
		return outcomes{reached, terminal}, st, err
	}
	full, _, baseline := run(Options{MaxSteps: o.MaxSteps, Exhaustive: true})
	var result Stats
	var failure error
	check := func(name string, opts Options) error {
		got, st, err := run(opts)
		if name == "selected" {
			result, failure = st, err
		}
		if baseline != nil {
			if err == nil {
				return fmt.Errorf("schedtest: %s missed exhaustive failure: %w", name, baseline)
			}
			a, b := baseline, err
			if f, ok := a.(*Failure); ok {
				a = f.Cause
			}
			if f, ok := b.(*Failure); ok {
				b = f.Cause
			}
			if failureSignature(a) != failureSignature(b) {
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
		if m.Mutation != nil && len(m.goals) == 0 {
			if err := check("compact", Options{Compact: true, MaxSteps: o.MaxSteps}); err != nil {
				return result, err
			}
		}
		o.Trace = nil
		o.OnCover = nil
		if m.Access != nil && (m.Delay == nil || m.ClockAccess != nil) && m.Actors <= 64 {
			o.Reduction = ReductionPartialOrder
			if err := check("partial order", o); err != nil {
				return result, err
			}
			o.Reduction = ReductionNone
		}
		if m.Actors <= 64 {
			if err := check("dynamic order", Options{Reduction: ReductionDynamicOrder, MaxSteps: o.MaxSteps}); err != nil {
				return result, err
			}
		}
		if m.Canonical != nil && len(m.goals) == 0 {
			o.Symmetry = true
			if err := check("symmetry", o); err != nil {
				return result, err
			}
		}
	}
	return result, failure
}
