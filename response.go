package schedtest

import (
	"fmt"
)

// Response requires that whenever When holds, Then holds at that state
// or at some later state on every fair continuation.
type Response[S comparable] struct {
	Name       string
	When, Then func(S) bool
}

// LeadsTo registers a recurring response on the interpreted runner.
// Both conditions are read-only and are evaluated at scheduling points.
func (s *Scenario) LeadsTo(name string, when, then func() bool) {
	interpreterOnly("LeadsTo")
}

type responseCheck struct {
	name       string
	when, then int64
}

func (m Machine[S]) hasProgress() bool { return m.Eventually != nil || len(m.Responses) != 0 }

// An optional action can stay enabled forever without being taken.
// At a state with no fairness obligation, stuttering forever is fair.
// Callers pass the nonempty offers of one state.
func (o Options) canStutter(offers []alternative) bool {
	if !o.Stutter || o.WeakFair {
		return false
	}
	for _, a := range offers {
		for v := range a.count {
			a.choice.Variant = v
			for _, fair := range o.FairActions {
				if fair(a.choice) {
					return false
				}
			}
		}
	}
	return true
}

// responses checks every response in one walk over the reachable states.
// Each response searches with its own copy of the traversal, so its Then
// condition never replaces the machine's Eventually. Pending searches
// share Tarjan positions, but never mark a state reached without an
// obligation as already checked with an obligation.
func (x *traversal[S]) responses(replay bool) (err error) {
	defer catchPanic(&err)
	if replay {
		for _, r := range x.machine.Responses {
			if err := x.machine.responseReplay(r, x.path, x.opts); err != nil {
				return fmt.Errorf("%s: %w", r.Name, err)
			}
		}
		return nil
	}
	searches := make([]progressSearch[S], len(x.machine.Responses))
	for i, r := range x.machine.Responses {
		t := *x
		t.machine.Eventually = r.Then
		searches[i] = progressSearch[S]{traversal: &t, parallel: true, position: make(map[S]int)}
	}
	seen := make(map[S]bool)
	var visit func(S) error
	visit = func(s S) error {
		if seen[s] {
			return nil
		}
		seen[s] = true
		for i, r := range x.machine.Responses {
			p := &searches[i]
			if _, checked := p.position[s]; checked || !r.When(s) || r.Then(s) {
				continue
			}
			p.path = x.path
			err := func() error {
				// A panic must report the path of the pending search.
				defer func() { x.path = p.path }()
				_, err := p.visitPending(s)
				return err
			}()
			if err != nil {
				return fmt.Errorf("%s: %w", r.Name, err)
			}
		}
		for _, a := range x.machine.offers(s) {
			for v := range a.count {
				if len(x.path) >= x.opts.MaxSteps {
					return pathLimit(x.opts.MaxSteps)
				}
				c := a.choice
				c.Variant = v
				x.path = append(x.path, c)
				if err := visit(x.machine.Resume(s, c)); err != nil {
					return err
				}
				x.path = x.path[:len(x.path)-1]
			}
		}
		return nil
	}
	return visit(x.machine.Initial)
}

func (m Machine[S]) responseReplay(r Response[S], path []Choice, o Options) error {
	s := m.Initial
	var pending []S
	for i := 0; ; i++ {
		// Call the conditions in the order of the search, since a condition
		// can panic on a state where the search does not ask it.
		if len(pending) > 0 || r.When(s) {
			if r.Then(s) {
				pending = pending[:0]
			} else {
				pending = append(pending, s)
			}
		}
		if i == len(path) {
			break
		}
		s = m.Resume(s, path[i])
	}
	if len(pending) == 0 {
		return nil
	}
	start := len(path) + 1 - len(pending)
	err := m.progressEnd(path[start:], pending, o)
	if e, ok := find[ProgressError](err); ok && e.CycleStart >= 0 {
		e.CycleStart += start
		return e
	}
	return err
}
