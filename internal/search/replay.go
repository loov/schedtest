package search

import (
	"slices"
)

// replay runs one path of a machine again. It calls the callbacks in the
// order of a serial search, so a path that a search reports fails in the
// same way. Everything that follows a path on a value machine uses it.
type replay[S comparable] struct {
	m     Machine[S]
	opts  Options // MaxSteps and the fairness options apply, no MaxSteps means no limit
	state S
	Path  []Choice
	// states holds the states along path if a progress condition needs them.
	states        []S
	Due           bool // Eventually has not held yet
	Open          bool // the last state offers a step, set by end
	covered       *coverage[S]
	progressPanic bool // a callback panicked while checking progress at the end of replay
}

// newReplay returns a replay that stands at the initial state.
func NewReplay[S comparable](m Machine[S], o Options) *replay[S] {
	return &replay[S]{m: m, opts: o, state: m.Initial, Path: []Choice{}}
}

// run follows route to its end or to the first failure.
func (r *replay[S]) Run(route []Choice) (err error) {
	defer CatchPanic(&err)
	if err := r.start(); err != nil {
		return err
	}
	for i, c := range route {
		// A search fails at the limit if the path can go on. If it cannot,
		// the next step is unavailable, which takes precedence over
		// Terminal as it does below the limit. A fair cycle may span
		// several shorter ones, so a progress witness replays in full.
		if r.opts.MaxSteps > 0 && i == r.opts.MaxSteps {
			if len(Offers(&r.m, r.state)) == 0 {
				return Unavailable(i, c)
			}
			if r.pending() {
				trial := *r
				if failure := trial.progressWitness(route[i:]); progressFailure(failure) {
					*r = trial
					return failure
				}
			}
			return PathLimit(i)
		}
		if err := r.step(c); err != nil {
			return err
		}
	}
	return r.end()
}

// progressWitness extends the path only while an obligation remains open.
func (r *replay[S]) progressWitness(rest []Choice) (err error) {
	// Conditions may panic beyond MaxSteps. As with a failed step, that
	// invalidates this speculative witness and leaves the original limit.
	defer CatchPanic(&err)
	for r.Due && len(rest) > 0 {
		if err := r.step(rest[0]); err != nil {
			return nil
		}
		rest = rest[1:]
	}
	if !r.Due {
		for _, q := range r.pendingResponses {
			for len(rest) > 0 {
				if err := r.step(rest[0]); err != nil {
					return nil
				}
				rest = rest[1:]
				if q.Then(r.state) {
					break
				}
			}
			if len(rest) == 0 {
				break
			}
		}
		if len(rest) > 0 {
			return nil
		}
	}
	// A terminal callback may itself return a ProgressError. Only the
	// progress checks below can justify extending the original path.
	if err := r.expandEnd(); err != nil {
		return nil
	}
	return r.checkProgress()
}

// start checks the conditions that a search evaluates in the initial state.
func (r *replay[S]) start() (err error) {
	defer CatchPanic(&err)
	if len(r.m.bind.Goals) > 0 {
		r.covered = &coverage[S]{pending: slices.Clone(r.m.bind.Goals)}
		if err := r.covered.attach(&r.m, &r.Path); err != nil {
			return err
		}
	}
	r.Due = r.m.Eventually != nil && !r.m.Eventually(r.state)
	if r.Due || len(r.m.Responses) > 0 {
		r.states = append(r.states, r.state)
	}
	return nil
}

// step takes c if the state offers it. It resolves the label again, because
// removing a step can change the next choice.
func (r *replay[S]) step(c Choice) (err error) {
	defer CatchPanic(&err)
	m := &r.m
	if c.Actor < 0 {
		if m.Delay == nil || m.Delay(r.state) != c.Delay {
			return Unavailable(len(r.Path), c)
		}
	} else {
		if c.Actor >= m.Actors {
			return Unavailable(len(r.Path), c)
		}
		label, n := m.Offer(r.state, c.Actor)
		if n < 0 {
			negativeCount(c.Actor)
		}
		if c.Variant >= n {
			return Unavailable(len(r.Path), c)
		}
		c.Label = label
	}
	r.Path = append(r.Path, c)
	next := m.Resume(r.state, c)
	if err := m.checkStep(r.state, c, next); err != nil {
		return Sound(err)
	}
	r.state = next
	r.Due = r.Due && !m.Eventually(next)
	if r.Due || len(m.Responses) > 0 {
		r.states = append(r.states, next)
	}
	return nil
}

// end checks the last state like a search that looks for the next step, and
// then the progress conditions of the whole path.
func (r *replay[S]) end() (err error) {
	defer CatchPanic(&err)
	if err := r.expandEnd(); err != nil {
		return Sound(err)
	}
	if err := r.checkProgress(); err != nil {
		return err
	}
	if n := r.opts.MaxSteps; n > 0 && (len(r.Path) > n || len(r.Path) == n && r.Open) {
		return PathLimit(n)
	}
	return nil
}

func (r *replay[S]) expandEnd() error {
	offers, err := r.m.expand(nil, &r.state)
	r.Open = len(offers) > 0
	return err
}

func (r *replay[S]) pending() bool {
	if r.Due {
		return true
	}
	for range r.pendingResponses {
		return true
	}
	return false
}

func (r *replay[S]) checkProgress() (err error) {
	// Fairness can change which offers and response predicates run.
	// Keep the phase even when the model supplies its own panic type.
	defer func() {
		if v := recover(); v != nil {
			r.progressPanic = true
			err = PanicError(v)
		}
	}()
	if r.Due {
		if err := r.m.progressEnd(r.Path, r.states, r.opts); err != nil {
			return err
		}
	}
	for i, q := range r.pendingResponses {
		err := r.m.progressEnd(r.Path[i:], r.states[i:], r.opts)
		if e, ok := Find[ProgressError](err); ok && e.CycleStart >= 0 {
			err = ProgressError{e.CycleStart + i}
		}
		if err != nil {
			return &responseFailure{q.Name, err}
		}
	}
	return nil
}

// pendingResponses yields responses still due at the end of replay.
// Follow each obligation to its end before asking the next condition,
// since a condition can panic in a state where the search does not ask it.
func (r *replay[S]) pendingResponses(yield func(int, Response[S]) bool) {
	checked := make([]int, len(r.m.Responses)) // states before it need no search of their own
	for i, s := range r.states {
		// A long witness can only explain obligations due at the limit.
		if n := r.opts.MaxSteps; n > 0 && i > n {
			return
		}
		for j, q := range r.m.Responses {
			if !q.starts(s, i < checked[j]) {
				continue
			}
			end := i + 1
			for end < len(r.states) && !q.Then(r.states[end]) {
				end++
			}
			checked[j] = end + 1
			if end < len(r.states) {
				continue
			}
			if !yield(i, q) {
				return
			}
			// A witness can extend the path until this obligation resolves.
			checked[j] = len(r.states)
		}
	}
}
