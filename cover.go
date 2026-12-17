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
	panic("schedtest: Cover requires the interpreted runner")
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

type coverage[S comparable] struct {
	pending []goal[S]
	hits    []Witness
}

func (c *coverage[S]) attach(x *traversal[S]) (err error) {
	defer catchPanic(&err)
	check := x.machine.Check
	observe := func(state S) {
		c.pending = slices.DeleteFunc(c.pending, func(g goal[S]) bool {
			if !g.holds(state) {
				return false
			}
			c.hits = append(c.hits, Witness{Name: g.name, Path: slices.Clone(x.path)})
			return true
		})
		if len(c.pending) == 0 {
			x.machine.Check = check
		}
	}
	x.machine.Check = func(s S) error {
		if check != nil {
			if err := check(s); err != nil {
				return err
			}
		}
		observe(s)
		return nil
	}
	observe(x.machine.Initial)
	return nil
}

func (c *coverage[S]) report(m Machine[S], opts Options, replay bool) error {
	if opts.OnCover != nil {
		for _, w := range c.hits {
			i := slices.IndexFunc(m.goals, func(g goal[S]) bool { return g.name == w.Name })
			w.Reduced = m.reduceWitness(w.Path, m.goals[i].holds)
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
func (m Machine[S]) reduceWitness(path []Choice, holds func(S) bool) []Choice {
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
		var actual []Choice
		if err := m.follow(candidate, &Stats{}, &actual, nil); err == hit {
			return &Failure{Path: actual, Cause: cause}
		}
		return nil
	})
	return slices.Clone(f.Reproducer())
}
