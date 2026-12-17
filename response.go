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
	panic("schedtest: LeadsTo requires the interpreted runner")
}

type responseCheck struct {
	name       string
	when, then int64
}

func (m Machine[S]) hasProgress() bool { return m.Eventually != nil || len(m.Responses) != 0 }

// An optional action can stay enabled forever without being taken.
// At a state with no fairness obligation, stuttering forever is fair.
func (o Options) canStutter(offers []alternative) bool {
	if !o.Stutter || o.WeakFair && len(offers) > 0 {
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

// Visit all reachable triggers, even those after an earlier response.
// Pending searches share Tarjan positions, but never mark a state reached
// without an obligation as already checked with an obligation.
func (x *traversal[S]) responses(replay bool) (err error) {
	defer catchPanic(&err)
	for _, r := range x.machine.Responses {
		if replay {
			err = x.machine.responseReplay(r, x.path, x.opts)
		} else {
			p := progressSearch[S]{traversal: x, parallel: true, position: make(map[S]int)}
			saved := x.machine.Eventually
			x.machine.Eventually = r.Then
			seen := make(map[S]bool)
			var visit func(S) error
			visit = func(s S) error {
				if seen[s] {
					return nil
				}
				seen[s] = true
				if _, checked := p.position[s]; !checked && r.When(s) && !r.Then(s) {
					if _, e := p.visitPending(s); e != nil {
						return e
					}
				}
				for _, a := range x.machine.offers(s) {
					for v := range a.count {
						c := a.choice
						c.Variant = v
						x.path = append(x.path, c)
						if e := visit(x.machine.Resume(s, c)); e != nil {
							return e
						}
						x.path = x.path[:len(x.path)-1]
					}
				}
				return nil
			}
			err = visit(x.machine.Initial)
			x.machine.Eventually = saved
		}
		if err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
	}
	return nil
}

func (m Machine[S]) responseReplay(r Response[S], path []Choice, o Options) error {
	s := m.Initial
	var pending []S
	for i := 0; ; i++ {
		if r.Then(s) {
			pending = pending[:0]
		} else if len(pending) > 0 || r.When(s) {
			pending = append(pending, s)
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
	if e, ok := err.(ProgressError); ok && e.CycleStart >= 0 {
		e.CycleStart += start
		return e
	}
	return err
}
