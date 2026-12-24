package schedtest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Cover requires a serial interpreted search to reach a state where ok
// holds. The predicate must be read-only. Replay reports the predicates
// reached on that path without requiring the others.
func (s *Scenario) Cover(name string, ok func() bool) {
	interpreterOnly("Cover")
}

// Witness describes the first path to a coverage goal and a shorter replay.
// Both paths can be passed to Schedule, including a zero-step path.
type Witness struct {
	Name          string
	Path, Reduced []Choice
}

type goal[S comparable] struct {
	name  string
	holds func(S) bool
}

// incompleteCoverage marks goals still pending when the search stopped early.
type incompleteCoverage struct{ error }

type coverage[S comparable] struct {
	pending []goal[S]
	hits    []Witness
}

func (c *coverage[S]) restore(f *frontier) error {
	if len(c.pending) != len(f.Goals) {
		return fmt.Errorf("schedtest: checkpoint coverage goals changed")
	}
	for i, g := range c.pending {
		if g.name != f.Goals[i] {
			return fmt.Errorf("schedtest: checkpoint coverage goals changed")
		}
	}
	for _, w := range f.Covered {
		i := slices.IndexFunc(c.pending, func(g goal[S]) bool { return g.name == w.Name })
		if i < 0 {
			return fmt.Errorf("schedtest: invalid checkpoint witness %q", w.Name)
		}
		c.pending = slices.Delete(c.pending, i, i+1)
	}
	c.hits = f.Covered
	return nil
}

// attach makes m.Check collect witnesses, for which path holds the steps
// so far.
func (c *coverage[S]) attach(m *Machine[S], path *[]Choice) (err error) {
	defer catchPanic(&err)
	check := m.Check
	observe := func(state S) {
		c.pending = slices.DeleteFunc(c.pending, func(g goal[S]) bool {
			if !g.holds(state) {
				return false
			}
			c.hits = append(c.hits, Witness{Name: g.name, Path: slices.Clone(*path)})
			return true
		})
		if len(c.pending) == 0 {
			m.Check = check
		}
	}
	m.Check = func(s S) error {
		if check != nil {
			if err := check(s); err != nil {
				return err
			}
		}
		observe(s)
		return nil
	}
	observe(m.Initial)
	return nil
}

func (c *coverage[S]) report(m Machine[S], opts Options, replay bool, overBudget func() bool) error {
	if opts.OnCover != nil {
		// A storage stop leaves the checkpoint open. Finish all reductions
		// before publishing any hits so a retry cannot report one twice.
		ready := slices.Clone(c.hits)
		for j := range ready {
			w := &ready[j]
			i := slices.IndexFunc(m.goals, func(g goal[S]) bool { return g.name == w.Name })
			// Schedule(nil) means a full search, and gob decodes a
			// saved empty path as nil. Keep zero-step witnesses
			// replayable.
			w.Path = append([]Choice{}, w.Path...)
			w.Reduced = append([]Choice{}, m.reduceWitness(w.Path, m.goals[i].holds, opts, overBudget)...)
			if overBudget() {
				return ErrStorageLimit
			}
		}
		for _, w := range ready {
			opts.OnCover(w)
		}
	}
	if !replay && len(c.pending) > 0 {
		names := make([]string, len(c.pending))
		for i, g := range c.pending {
			names[i] = g.name
		}
		return fmt.Errorf("schedtest: unreached coverage goals: %s", strings.Join(names, ", "))
	}
	return nil
}

// Reuse the failure reducer. A candidate succeeds only when replay reaches
// the same predicate through valid choices and successful safety checks.
func (m Machine[S]) reduceWitness(path []Choice, holds func(S) bool, o Options, overBudget func() bool) []Choice {
	hit := errors.New("coverage witness")
	const cause = Violation("coverage witness")
	f := Failure{Path: path, Cause: cause}
	check := m.CheckTransition
	m.CheckTransition = func(before S, c Choice, after S) error {
		if check != nil {
			if err := check(before, c, after); err != nil {
				return err
			}
		}
		if holds(after) {
			return hit
		}
		return nil
	}
	f.minimize(func(candidate []Choice) *Failure {
		if overBudget() {
			return nil
		}
		r := m.newReplay(o)
		if wraps(r.run(candidate), hit) {
			return &Failure{Path: r.path, Cause: cause}
		}
		return nil
	})
	return f.Reproducer()
}
