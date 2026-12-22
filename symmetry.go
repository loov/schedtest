package schedtest

import (
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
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
//
// With a limit it stops after that many pairs for each swap. It then takes the
// pairs in a random order, so that they do not all lie on one path, and also
// compares what the checks say. The error of stop, if not nil, ends it before.
func (m Machine[Snapshot]) verifyExchange(limit int, stop func() error) (map[Snapshot]Snapshot, error) {
	random := rand.New(rand.NewPCG(1, 2))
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
	step := func(s Snapshot, c Choice) (next Snapshot, err error) {
		if limit > 0 {
			err = stop()
		}
		if err == nil {
			next = m.Resume(s, c)
		}
		return next, err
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
			push := func(a, b Snapshot, c, d Choice) error {
				var next pair
				var err error
				if next.a, err = step(a, c); err == nil {
					next.b, err = step(b, d)
				}
				stack = append(stack, next)
				return err
			}
			for len(stack) > 0 && (limit == 0 || len(pairs) < limit) {
				if limit > 0 {
					if err := stop(); err != nil {
						return nil, err
					}
					i, last := random.IntN(len(stack)), len(stack)-1
					stack[i], stack[last] = stack[last], stack[i]
				}
				p := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				a, b := p.a, p.b
				if other, ok := pairs[a]; ok {
					if other != b {
						return nil, swap("state identity")
					}
					// A step returned to the initial state, which the
					// first pair does not check.
					if limit > 0 && a == m.Initial && m.stateError(a) != nil {
						return nil, swap("the checks")
					}
					continue
				}
				pairs[a] = b
				if limit > 0 && a != m.Initial && (m.stateError(a) != nil || m.stateError(b) != nil) {
					return nil, swap("the checks")
				}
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
						if err := push(a, b, Choice{Actor: i, Label: l, Variant: v}, Choice{Actor: j, Label: r, Variant: w}); err != nil {
							return nil, err
						}
					}
				}
				if m.Delay != nil {
					d := m.Delay(a)
					if d != m.Delay(b) {
						return nil, swap("clock")
					}
					if d > 0 {
						c := Choice{Actor: -1, Delay: d}
						if err := push(a, b, c, c); err != nil {
							return nil, err
						}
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

// outOfTime is what a test reports if the deadline ends it.
const outOfTime = "the time limit ended the test of the symmetry"

func past(deadline time.Time) bool { return !deadline.IsZero() && !time.Now().Before(deadline) }

// stateError returns what the checks say about one state.
func (m *Machine[Snapshot]) stateError(s Snapshot) error {
	if m.Check != nil {
		if err := m.Check(s); err != nil {
			return err
		}
	}
	if m.Terminal != nil && len(m.offers(s)) == 0 {
		return m.Terminal(s)
	}
	return nil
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
// keep to the limits of the options. If the first one used them up, it returns
// done as an incomplete search and false.
func (m Machine[Snapshot]) withoutSymmetry(o Options, deadline time.Time, done Stats, why string) (st Stats, repeated bool, err error) {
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
		return done, false, nil
	}
	st, err = m.Explore(o)
	st.Runs += done.Runs
	st.Steps += done.Steps
	st.SymmetryDropped = why
	return st, true, err
}

// sampleSize returns how many states to sample after a search of that many. The
// full graph has up to n! times as many for n actors, and a wrong key can show
// in few of them. Eight times the search found every wrong key of the machines
// tried, where a sample of its size missed four in ten. Beyond 50,000 states
// that would take too long, so there the factor falls to one.
func sampleSize(states int) int {
	return max(states, min(8*states, 50_000), symcheck.States)
}

// sampleSymmetry tests the symmetry that the caller of a hand-written machine
// or a generated plan declared, after a search with it passed. It has no way to
// rename the actors of such a state, so it walks part of the graph without any
// reduction and compares each state with the first one that has its key. It
// takes sampleSize states. It returns the difference as an asymmetry. A test
// that the deadline cuts says nothing about the rest, so that is an asymmetry
// too. The states of the test count toward maxBytes.
func (m Machine[Snapshot]) sampleSymmetry(states int, deadline time.Time, maxBytes int64) (err error) {
	if symcheck.States <= 0 {
		return nil
	}
	limit := sampleSize(states)
	defer func() {
		if err != nil && !errors.Is(err, ErrStorageLimit) {
			err = &asymmetry{what: err.Error()}
		}
	}()
	defer catchPanic(&err)
	// The search looks at its limits before each step too.
	stop := func() error {
		if past(deadline) {
			return errors.New(outOfTime)
		}
		if maxBytes > 0 && m.StorageBytes() > maxBytes {
			return ErrStorageLimit
		}
		return nil
	}
	if len(m.exchange) > 0 {
		swaps := 0
		for _, g := range m.exchange {
			swaps += g.count - 1
		}
		if _, err := m.verifyExchange(max(limit/swaps, symcheck.States), stop); err != nil {
			return err
		}
	}
	// after lists the successors of s, and the keys of those that the search
	// follows and of all.
	after := func(s Snapshot) (next []Snapshot, followed, all map[Snapshot]bool, err error) {
		followed, all = map[Snapshot]bool{}, map[Snapshot]bool{}
		for _, a := range m.offers(s) {
			for v := range a.count {
				if err := stop(); err != nil {
					return nil, nil, nil, err
				}
				c := a.choice
				c.Variant = v
				n := m.Resume(s, c)
				next = append(next, n)
				key := m.Canonical(n)
				all[key] = true
				if c.Actor < 0 || m.Representative == nil || m.Representative(s, c.Actor) {
					followed[key] = true
				}
			}
		}
		return next, followed, all, nil
	}
	first := map[Snapshot]Snapshot{}
	// The checks apply to the initial state only after a step back to it, so
	// it counts as seen from then on.
	seen := map[Snapshot]bool{}
	open := []Snapshot{m.Initial}
	random := rand.New(rand.NewPCG(1, 2))
	for n := 0; n < limit && len(open) > 0; n++ {
		if err := stop(); err != nil {
			return err
		}
		i, last := random.IntN(len(open)), len(open)-1
		s := open[i]
		open[i], open = open[last], open[:last]
		if n > 0 {
			if failure := m.stateError(s); failure != nil {
				return fmt.Errorf("a state that the search left out fails: %s", failure)
			}
		}
		next, followed, all, err := after(s)
		if err != nil {
			return err
		}
		// Interchangeable holds actors back whose steps come later, which
		// verifyExchange covers.
		if len(m.exchange) == 0 && !maps.Equal(followed, all) {
			return errors.New("Representative leaves out a step that no other actor stands for")
		}
		key := m.Canonical(s)
		if was, ok := first[key]; !ok {
			first[key] = s
		} else {
			_, _, before, err := after(was)
			if err != nil {
				return err
			}
			if !maps.Equal(before, all) {
				return errors.New("states with one canonical key lead to different states")
			}
			if m.Delay != nil && m.Delay(was) != m.Delay(s) {
				return errors.New("states with one canonical key have different clock steps")
			}
		}
		for _, n := range next {
			if !seen[n] {
				seen[n] = true
				open = append(open, n)
			}
		}
	}
	return nil
}
