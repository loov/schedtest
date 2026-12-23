package schedtest

// Response requires that whenever When holds, Then holds at that state
// or at some later state on every fair continuation.
type Response[S comparable] struct {
	Name       string
	When, Then func(S) bool
}

// starts checks the trigger even if a pending search already checked
// Then here. The same state can be reached without that obligation.
func (r Response[S]) starts(s S, checked bool) bool {
	return r.When(s) && !checked && !r.Then(s)
}

// LeadsTo registers a recurring response on the interpreted runner.
// Both conditions are read-only and are evaluated at scheduling points.
func (s *Scenario) LeadsTo(name string, when, then func() bool) {
	interpreterOnly("LeadsTo")
}

type responseFailure struct {
	name  string
	cause error
}

func (e *responseFailure) Error() string { return e.name + ": " + e.cause.Error() }
func (e *responseFailure) Unwrap() error { return e.cause }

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
	if len(o.FairActions) == 0 {
		return true
	}
	for _, a := range offers {
		for v := range a.count {
			a.choice.Variant = v
			for _, fair := range o.FairActions {
				if fair.matches(a.choice) {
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
func (x *traversal[S]) responses() (err error) {
	defer catchPanic(&err)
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
			if _, checked := p.position[s]; !r.starts(s, checked) {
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
				return &responseFailure{r.Name, err}
			}
		}
		start := len(x.offers)
		x.offers = x.machine.appendOffers(x.offers, &s)
		for _, a := range x.offers[start:] {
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
		x.offers = x.offers[:start]
		return nil
	}
	return visit(x.machine.Initial)
}
