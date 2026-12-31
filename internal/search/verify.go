package search

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"time"
)

// The generated key handles worker order during ordinary search.
// Only Verify should replay the declared swaps, even when the key
// preserves every position. Interchangeable would also prune entries.
type laneVerification[S comparable] struct {
	groups        []ActorRange
	transfers     func(S, int, func(index, peer, other int))
	pinned, orbit func(S) S
}

// A suspended peer pointer can pin two otherwise equivalent states.
// Both are still valid successors of the same representative step.
// Check that step against the full permutation, before the search
// conservatively splits classes. Check a caller's replacement key as is.
func (m Machine[S]) symmetryProof(reduction Reduction) Machine[S] {
	if reduction == ReductionDPOR {
		// DPOR considers every enabled actor before backtracking.
		m.Representative = nil
	}
	if l := m.bind.compiledLanes; l != nil && l.orbit != nil && reflect.ValueOf(m.Canonical) == reflect.ValueOf(l.pinned) {
		m.Canonical = l.orbit
	}
	return m
}

func (l *laneVerification[S]) variants(s S, id int) []VariantID {
	var out []VariantID
	l.transfers(s, id, func(index, peer, other int) {
		out = append(out, VariantID{Number: index, Peer: peer, Other: other, Lane: -1})
	})
	return out
}

// A verificationError keeps disputed failures available to errors.As.
// The schedule of such a failure may pass under ordinary execution.
type verificationError struct{ error }

func (e *verificationError) Unwrap() error { return e.error }

func verificationErrorf(format string, args ...any) error {
	return &verificationError{fmt.Errorf(format, args...)}
}

// verify compares a finite value search with exhaustive execution.
// Backtracking may skip intermediate states, so it only needs to match
// terminal outcomes. The probes replace Check and Terminal, so a lane
// walk never runs here and only the declared swaps are checked.
func (m Machine[Snapshot]) verify(o Options) (result Stats, err error) {
	defer func() {
		if err != nil {
			result.Complete, result.BoundComplete = false, false
		}
	}()
	defer CatchPanic(&err)
	o.Verify = false
	// outcomes keeps terminal states separate from the full set of visited states.
	type outcomes struct{ reached, terminal map[Snapshot]bool }
	run := func(opts Options) (outcomes, Stats, error) {
		var reached map[Snapshot]bool
		terminal := make(map[Snapshot]bool)
		probe := m
		// Check history against the caller's machine before the
		// verification probes wrap Terminal and Check.
		probe.History = m.replayHistory()
		probe.bind.Untested = true
		probe.Terminal = func(s Snapshot) error {
			terminal[s] = true
			if m.Terminal != nil {
				return m.Terminal(s)
			}
			return nil
		}
		if opts.Reduction != ReductionEntry && opts.Reduction != ReductionDPOR {
			reached = make(map[Snapshot]bool)
			probe.Check = func(s Snapshot) error {
				reached[s] = true
				if m.Check != nil {
					return m.Check(s)
				}
				return nil
			}
		}
		if opts.Compact && m.bind.bound != nil {
			// Replacing the value callbacks disconnects their observers.
			// Record the same states through the original compact views.
			record := func(states map[Snapshot]bool, view func(*Snapshot) error) func(*Snapshot) error {
				if states == nil || view == nil {
					return view
				}
				return func(s *Snapshot) error {
					states[*s] = true
					return view(s)
				}
			}
			views := m.observers()
			views.Check = record(reached, views.Check)
			views.Terminal = record(terminal, views.Terminal)
			probe.BindObservers(views)
		}
		st, err := probe.Explore(opts)
		return outcomes{reached, terminal}, st, err
	}
	full, _, baseline := run(Options{MaxSteps: o.MaxSteps, Exhaustive: true})
	// A cycle makes the reference run out of steps. Any other failure is
	// real and the reductions must report it too.
	if _, ok := Find[PathLimit](baseline); ok && m.cyclic(o.MaxSteps) {
		return Stats{}, fmt.Errorf("schedtest: verification requires an acyclic state space")
	}
	check := func(name string, opts Options, got outcomes, err error) error {
		// A configuration error is not a disagreement with the reference.
		if PlanIssue(err) {
			return err
		}
		if baseline != nil {
			if _, ok := Find[PathLimit](baseline); ok && err == nil {
				// Merging states can cut off a path that is too long
				// for the reference, which then compared nothing.
				return fmt.Errorf("schedtest: exhaustive search needs more than %d steps on a path; raise MaxSteps to verify", o.MaxSteps)
			}
			if err == nil {
				return verificationErrorf("schedtest: %s missed exhaustive failure: %w", name, baseline)
			}
			// A model can have several bugs, and a wrong reduction can
			// report any of them on a path that does not fail. Only an
			// error without a path, such as a missed goal, has to be the
			// same.
			same, issue := Fails(m, err, baseline, o.MaxSteps)
			if issue != nil {
				return verificationErrorf("%s: %w: %w", name, issue, err)
			}
			if !same {
				if Has[*Failure](err) {
					return verificationErrorf("schedtest: %s reported a different failure, which its path does not reproduce without the reduction: %w\nexhaustive: %w", name, err, baseline)
				}
				return verificationErrorf("schedtest: %s reported a different failure: %w\nexhaustive: %w", name, err, baseline)
			}
			return nil
		}
		if err != nil {
			return verificationErrorf("schedtest: %s failed but exhaustive search passed: %w", name, err)
		}
		// Check every key we will use to compare the two searches,
		// including keys supplied after compilation.
		useKey := opts.Symmetry && (m.bind.Managed == nil || !m.bind.Managed.Indexed())
		proof := m.symmetryProof(opts.Reduction)
		if useKey {
			if err := proof.verifyKeys(full.reached); err != nil {
				return err
			}
		}
		if opts.Symmetry && m.bind.compiledLanes != nil {
			for _, g := range m.bind.compiledLanes.groups {
				if err := m.verifySwaps(g, nil); err != nil {
					return err
				}
			}
		}
		var exchange map[Snapshot]Snapshot
		if opts.Symmetry && len(m.bind.Exchange) > 0 {
			exchange, err = VerifyExchange(m)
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
				if useKey {
					s = proof.Canonical(s)
				}
				keys[s] = true
			}
			return keys
		}
		if !maps.Equal(comparableStates(got.terminal), comparableStates(full.terminal)) {
			return fmt.Errorf("schedtest: %s reached different terminal states from exhaustive search", name)
		}
		if got.reached != nil && !maps.Equal(comparableStates(got.reached), comparableStates(full.reached)) {
			return fmt.Errorf("schedtest: %s reached different states from exhaustive search", name)
		}
		return nil
	}
	// Only the selected search receives the caller's callbacks and
	// supplies the result. Probe other reductions for a plain search.
	got, result, failure := run(o)
	if err := check("selected", o, got, failure); err != nil {
		return result, err
	}
	if o.Reduction != ReductionNone || o.Symmetry || o.Compact {
		return result, failure
	}
	for _, probe := range []struct {
		name string
		opts Options
	}{
		{"compact", Options{Compact: true}},
		{"partial order", Options{Reduction: ReductionPartialOrder}},
		{"dynamic order", Options{Reduction: ReductionDynamicOrder}},
		{"symmetry", Options{Symmetry: true}},
	} {
		probe.opts.MaxSteps = o.MaxSteps
		if Validate(&m, probe.opts) != nil {
			continue
		}
		got, _, err := run(probe.opts)
		if issue := check(probe.name, probe.opts, got, err); issue != nil {
			return result, issue
		}
	}
	return result, failure
}

// verifyKeys checks the successor sets of hand-written and generated
// keys before comparing the reduced graph through those same keys.
func (m Machine[S]) verifyKeys(states map[S]bool) error {
	type behavior struct {
		next  map[S]bool
		delay time.Duration
	}
	first := map[S]behavior{}
	check := func(s S) error {
		var b behavior
		b.next = map[S]bool{}
		followed := map[S]bool{}
		var required []S
		for _, a := range Offers(&m, s) {
			c := a.Choice
			if c.Actor < 0 {
				b.delay = c.Delay
			}
			keep, need := m.representative(s, c.Actor)
			for c.Variant = range a.Count {
				key := m.Canonical(m.Resume(s, c))
				b.next[key] = true
				if keep {
					followed[key] = true
				} else if need {
					required = append(required, key)
				}
			}
		}
		for _, key := range required {
			if !followed[key] {
				return fmt.Errorf("schedtest: Representative omits a successor")
			}
		}
		key := m.Canonical(s)
		if prev, ok := first[key]; ok && (prev.delay != b.delay || !maps.Equal(prev.next, b.next)) {
			return fmt.Errorf("schedtest: states with one canonical key have different successors or delays")
		}
		first[key] = b
		return nil
	}
	if err := check(m.Initial); err != nil {
		return err
	}
	for s := range states {
		if err := check(s); err != nil {
			return err
		}
	}
	return nil
}

var errCauseComparison = errors.New("schedtest: cannot compare failure causes")

// A reduction keeps the input and actor IDs. Compare values, including
// detail that failureSignature drops during minimization. A recovered
// panic keeps its value but has a different stack during replay.
func Fails[Snapshot comparable](m Machine[Snapshot], err, baseline error, maxSteps int) (bool, error) {
	f, ok := Find[*Failure](err)
	if !ok {
		return compareValues(err, baseline, errCauseComparison)
	}
	r := NewReplay(m, Options{MaxSteps: maxSteps})
	cause := r.Run(f.Path)
	if cause == nil || !slices.Equal(r.Path, f.Path) {
		return false, nil
	}
	p, panicked := Find[*PanicFailure](cause)
	q, again := Find[*PanicFailure](f.Cause)
	if panicked && again {
		return ComparePanics(p.Raw, q.Raw)
	}
	return compareValues(cause, f.Cause, errCauseComparison)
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
