package search

import (
	"fmt"
	"slices"
	"strings"
)

// Cover requires a serial model search to reach a state where ok
// holds. The predicate must be read-only. Replay reports the predicates
// reached on that path without requiring the others.
func (s *Scenario) Cover(name string, ok func() bool) {
	requireModel("Cover")
}

// Witness describes the first path to a coverage goal and a shorter replay.
// Both paths can be passed to Schedule, including a zero-step path.
type Witness struct {
	Name          string
	Path, Reduced []Choice
}

type Goal[S comparable] struct {
	name  string
	holds func(S) bool
}

// Keep goal names separate when verifying a pathless failure.
type missedGoals []string

func (m missedGoals) Error() string {
	return "schedtest: unreached coverage goals: " + strings.Join(m, ", ")
}

// incompleteCoverage marks goals still pending when the search stopped early.
type IncompleteCoverage struct{ error }

type coverage[S comparable] struct {
	pending []Goal[S]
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
		i := slices.IndexFunc(c.pending, func(g Goal[S]) bool { return g.name == w.Name })
		if i < 0 {
			return fmt.Errorf("schedtest: invalid checkpoint witness %q", w.Name)
		}
		c.pending = slices.Delete(c.pending, i, i+1)
	}
	c.hits = f.Covered
	return nil
}

// keep takes over the witnesses that an earlier search of the same goals found.
func (c *coverage[S]) keep(hits []Witness) {
	c.hits = slices.Clone(hits)
	c.pending = slices.DeleteFunc(c.pending, func(g Goal[S]) bool {
		return slices.ContainsFunc(hits, func(w Witness) bool { return w.Name == g.name })
	})
}

// attach makes m.Check collect witnesses, for which path holds the steps
// so far.
func (c *coverage[S]) attach(m *Machine[S], path *[]Choice) (err error) {
	defer CatchPanic(&err)
	check := m.Check
	observe := func(state S) {
		c.pending = slices.DeleteFunc(c.pending, func(g Goal[S]) bool {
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

func (c *coverage[S]) report(m Machine[S], opts Options, replay []Choice, overBudget func() bool) error {
	if opts.OnCover != nil {
		// A storage stop leaves the checkpoint open. Finish all reductions
		// before publishing any hits so a retry cannot report one twice.
		ready := slices.Clone(c.hits)
		for j := range ready {
			w := &ready[j]
			// A successful replay can discharge a progress obligation
			// after the first hit. Keep that suffix if the hit alone fails.
			if len(w.Path) < len(replay) && m.hasProgress() && NewReplay(m, opts).Run(w.Path) != nil {
				w.Path = replay
			}
			// Schedule(nil) means a full search, and gob decodes a
			// saved empty path as nil. Keep zero-step witnesses
			// replayable.
			w.Path = append([]Choice{}, w.Path...)
			w.Reduced = append([]Choice{}, m.reduceWitness(w.Path, w.Name, opts, overBudget)...)
			if overBudget() {
				return ErrStorageLimit
			}
		}
		for _, w := range ready {
			opts.OnCover(w)
		}
	}
	if replay == nil && len(c.pending) > 0 {
		names := make([]string, len(c.pending))
		for i, g := range c.pending {
			names[i] = g.name
		}
		return missedGoals(names)
	}
	return nil
}

// A shorter path must reach the same goal and pass replay's end checks.
func (m Machine[S]) reduceWitness(path []Choice, name string, o Options, overBudget func() bool) []Choice {
	const cause = Violation("coverage witness")
	f := Failure{Path: path, Cause: cause}
	f.minimize(func(candidate []Choice) *Failure {
		if overBudget() {
			return nil
		}
		r := NewReplay(m, o)
		if r.Run(candidate) == nil && slices.ContainsFunc(r.covered.hits, func(w Witness) bool { return w.Name == name }) {
			return &Failure{Path: r.Path, Cause: cause}
		}
		return nil
	})
	return f.Reproducer()
}

func NewGoal[S comparable](name string, holds func(S) bool) Goal[S] { return Goal[S]{name, holds} }
