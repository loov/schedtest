package schedtest

import (
	"fmt"
	"strings"
	"time"

	"github.com/loov/schedtest/internal/symcheck"
)

// Interchangeable declares that any permutation of these actors and
// their associated data preserves the behavior and checks of m. With
// Symmetry enabled an unstarted actor waits for earlier unstarted peers
// in the group that can run, so first steps follow registration order.
// Later steps remain unrestricted. Only use this for roles with no
// distinguished member, priority or ordering by actor ID.
//
// Set Actors, Offer and Unstarted before calling it. The first-entry
// rule keeps the Offer and Unstarted passed in here, so replacing them
// later does not change it. It panics if the group has fewer than two
// actors or lies outside 0..Actors-1, or if Offer or Unstarted is nil.
func (m Machine[Snapshot]) Interchangeable(first, count int) Machine[Snapshot] {
	switch {
	case m.Unstarted == nil:
		panic("schedtest: Interchangeable requires Unstarted")
	case m.Offer == nil:
		panic("schedtest: Interchangeable requires Offer")
	case count < 2:
		panic(fmt.Sprintf("schedtest: interchangeable group of %d actors, need at least 2", count))
	case first < 0 || first > m.Actors-count:
		panic(fmt.Sprintf("schedtest: interchangeable actors %d..%d outside 0..%d", first, first+count-1, m.Actors-1))
	}
	// Without a canonical key the reason lists every group declared here.
	describe := m.Canonical == nil || m.symmetryReason != "" && m.symmetryReason == exchangeReason(m.exchange)
	offer, unstarted, previous := m.Offer, m.Unstarted, m.Representative
	// Scans earlier peers, so a group of n costs O(n) per call.
	m.Representative = func(s Snapshot, id int) bool {
		if first <= id && id < first+count && unstarted(s, id) {
			for j := first; j < id; j++ {
				if !unstarted(s, j) {
					continue
				}
				if _, n := offer(s, j); n > 0 {
					return false
				}
			}
		}
		return previous == nil || previous(s, id)
	}
	if m.Canonical == nil {
		m.Canonical = func(s Snapshot) Snapshot { return s }
	}
	m.exchange = append(m.exchange[:len(m.exchange):len(m.exchange)], actorRange{first, count})
	if describe {
		m.symmetryReason = exchangeReason(m.exchange)
	}
	return m
}

// exchangeReason describes groups that only use registration order.
func exchangeReason(groups []actorRange) string {
	var b strings.Builder
	for i, g := range groups {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%d..%d", g.first, g.first+g.count-1)
	}
	return "actors " + b.String() + " use registration order on first entry"
}

// actorRange identifies a contiguous group of interchangeable actors.
type actorRange struct{ first, count int }

// verifyExchange follows pairs of schedules from the root to check each
// generating swap independently of first-use pruning. Corresponding
// states must agree on enabled choices and clock steps. A choice of one
// of the swapped actors or its slot corresponds to that of the other, and
// any other choice to the same one. Checks need no
// comparison because verify calls this only after the exhaustive search
// passed every reachable state on both sides.
func (m Machine[Snapshot]) verifyExchange() (map[Snapshot]Snapshot, error) {
	parent := make(map[Snapshot]Snapshot)
	find := func(s Snapshot) Snapshot {
		for {
			p, ok := parent[s]
			if !ok || p == s {
				return s
			}
			s = p
		}
	}
	type pair struct{ a, b Snapshot }
	for _, g := range m.exchange {
		for left := g.first; left < g.first+g.count-1; left++ {
			swap := func(what string) error {
				return fmt.Errorf("schedtest: swapping actors %d and %d changes %s", left, left+1, what)
			}
			pairs := map[Snapshot]Snapshot{}
			// An explicit stack keeps deep state spaces off the call stack.
			stack := []pair{{m.Initial, m.Initial}}
			for len(stack) > 0 {
				p := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				a, b := p.a, p.b
				if other, ok := pairs[a]; ok {
					if other != b {
						return nil, swap("state identity")
					}
					continue
				}
				pairs[a] = b
				x, y := find(a), find(b)
				if x != y {
					parent[y] = x
				}
				for i := range m.Actors {
					j := i
					if i == left {
						j++
					} else if i == left+1 {
						j--
					}
					l, n := m.Offer(a, i)
					r, k := m.Offer(b, j)
					if n != k {
						return nil, swap("enabled choices")
					}
					var same []int
					if x, ok := any(a).(ModelState); ok && n > 1 && m.model != nil && m.model.indexed != nil {
						if same = m.model.swapVariants(x, any(b).(ModelState), i, j, left); same == nil {
							return nil, swap("enabled choices")
						}
					}
					for v := range n {
						w := v
						if same != nil {
							w = same[v]
						}
						stack = append(stack, pair{m.Resume(a, Choice{Actor: i, Label: l, Variant: v}), m.Resume(b, Choice{Actor: j, Label: r, Variant: w})})
					}
				}
				if m.Delay != nil {
					d := m.Delay(a)
					if d != m.Delay(b) {
						return nil, swap("clock")
					}
					if d > 0 {
						c := Choice{Actor: -1, Delay: d}
						stack = append(stack, pair{m.Resume(a, c), m.Resume(b, c)})
					}
				}
			}
		}
	}
	for k := range parent {
		parent[k] = find(k)
	}
	return parent, nil
}

// untestable tells why a search may not merge states, although the machine has
// a canonical key. The test of a compiled machine knows only the callbacks that
// the interpreter made.
func (m *Machine[Snapshot]) untestable() string {
	p := m.model
	if m.untested || p == nil || m.built == nil || symcheck.States <= 0 {
		return ""
	}
	if name := m.changed(m.built, inWalk); name != "" {
		return "the test of the symmetry does not know the replaced Machine." + name
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asymmetric
}

// withoutSymmetry repeats a search that did the work in done. Both together
// keep to the limits of the options.
func (m Machine[Snapshot]) withoutSymmetry(o Options, deadline time.Time, done Stats, why string) (Stats, error) {
	o.Symmetry, o.Auto = false, false
	if m.validate(o) != nil {
		o.Reduction = ReductionNone // such as Access for more than 64 actors
	}
	left := true
	if !deadline.IsZero() {
		o.TimeLimit = time.Until(deadline)
		left = o.TimeLimit > 0
	}
	if o.MaxRuns > 0 {
		o.MaxRuns -= done.Runs
		left = left && o.MaxRuns > 0
	}
	if !left {
		done.Complete, done.BoundComplete = false, false
		done.SymmetryDropped = why
		return done, nil
	}
	st, err := m.Explore(o)
	st.Runs += done.Runs
	st.Steps += done.Steps
	st.SymmetryDropped = why
	return st, err
}
