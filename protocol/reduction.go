package protocol

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/loov/schedtest/internal/statekey"
)

// CheckReduction checks one state's outgoing steps against a reduction
// that deterministically keeps a prefix of the original offers. It returns the number of
// commuting pairs checked. Call it from Observe on the unreduced graph.
//
// For every retained A and omitted B, B must remain possible after A,
// and the reduction must still offer A after B. Both paths must agree.
// If actions can repeat, here or after an omitted step, supply join to
// identify the expected final state from the two immediate successors. Return false for a conflict.
//
// This checks local commutation and replay indices. Run both searches
// to check invariants and progress on the entire model.
func (m Model[S]) CheckReduction(s S, reduced func(S, *Steps[S]), join func(a, b S) (S, bool)) (int, error) {
	if m.Next == nil || reduced == nil {
		return 0, fmt.Errorf("protocol: missing transition function")
	}
	check := statekey.NeedsCheck(reflect.TypeFor[S]())
	if check && !validKey(s) {
		return 0, fmt.Errorf("protocol: state must be comparable and contain no NaN")
	}
	var full, kept Steps[S]
	m.Next(s, &full)
	reduced(s, &kept)
	n := len(kept.edges)
	if err := checkPrefix(&full, &kept, check); err != nil {
		return 0, err
	}
	if n == len(full.edges) {
		return 0, nil
	}
	actions := make(map[string]bool)
	if join == nil {
		if err := unique(&full, actions); err != nil {
			return 0, err
		}
	}
	pairs := 0
	var ab, ba, original Steps[S]
	// Only the reduced offers are needed after validating an omitted
	// successor. Save them on first use to preserve the error order.
	// Limit cached edges to a linear multiple of the original fanout.
	// Recompute larger deterministic prefixes without keeping every
	// successor of every omitted action live at the same time.
	budget := 8 * len(full.edges)
	var saved []Steps[S]
	if n > 1 {
		saved = make([]Steps[S], len(full.edges)-n)
	}
	for i, a := range kept.edges {
		ab.edges = ab.edges[:0]
		ab.required = false
		m.Next(a.state, &ab)
		if err := ab.validateStates(check); err != nil {
			return pairs, fmt.Errorf("after %v: %w", Step{a.action, i}, err)
		}
		for j, b := range full.edges[n:] {
			if i == 0 {
				ba.edges, original.edges = ba.edges[:0], original.edges[:0]
				ba.required, original.required = false, false
				reduced(b.state, &ba)
				m.Next(b.state, &original)
				if err := checkPrefix(&original, &ba, check); err != nil {
					return pairs, fmt.Errorf("after %v: %w", Step{b.action, n + j}, err)
				}
				if join == nil {
					if err := unique(&original, actions); err != nil {
						return pairs, fmt.Errorf("after %v: %w", Step{b.action, n + j}, err)
					}
				}
				if saved != nil && len(ba.edges) <= budget {
					budget -= len(ba.edges)
					saved[j].edges = slices.Clone(ba.edges)
				}
			} else if saved[j].edges == nil {
				ba.edges, ba.required = ba.edges[:0], false
				reduced(b.state, &ba)
			}
			after := ba
			if i > 0 && saved[j].edges != nil {
				after = saved[j]
			}
			conflict := func() error {
				return fmt.Errorf("protocol: %v and %v do not commute", Step{a.action, i}, Step{b.action, n + j})
			}
			var want S
			if join != nil {
				var ok bool
				want, ok = join(a.state, b.state)
				if !ok {
					return pairs, conflict()
				}
				if check && !validKey(want) {
					return pairs, fmt.Errorf("protocol: join state must be comparable and contain no NaN")
				}
			}
			left, ok1, ambiguous1 := successor(ab, b, want, join != nil, check)
			right, ok2, ambiguous2 := successor(after, a, want, join != nil, check)
			if ambiguous1 {
				return pairs, fmt.Errorf("after %v: protocol: repeated action %q requires a join function", Step{a.action, i}, b.action)
			}
			if ambiguous2 {
				return pairs, fmt.Errorf("after %v: protocol: repeated action %q requires a join function", Step{b.action, n + j}, a.action)
			}
			if !ok1 || !ok2 || !sameState(left, right, check) {
				return pairs, conflict()
			}
			pairs++
		}
	}
	return pairs, nil
}

// unique rejects repeated actions, which make the commuting successor
// ambiguous without a join function.
func unique[S comparable](steps *Steps[S], seen map[string]bool) error {
	// A short scan is cheaper than filling a map for small fanouts.
	if len(steps.edges) > 24 {
		clear(seen)
		for i := range steps.edges {
			action := steps.edges[i].action
			if seen[action] {
				return fmt.Errorf("protocol: repeated action %q requires a join function", action)
			}
			seen[action] = true
		}
		return nil
	}
	for i := range steps.edges {
		action := steps.edges[i].action
		for j := range i {
			if action == steps.edges[j].action {
				return fmt.Errorf("protocol: repeated action %q requires a join function", action)
			}
		}
	}
	return nil
}

func (s *Steps[S]) validateStates(check bool) error {
	if check {
		for i, e := range s.edges {
			if !validKey(e.state) {
				return fmt.Errorf("protocol: state after %v must be comparable and contain no NaN", Step{e.action, i})
			}
		}
	}
	return nil
}

// sameState compares validated states with the signed zero distinction
// used by Model.Explore.
func sameState[S comparable](x, y S, check bool) bool {
	return x == y && (!check || statekey.Signs(x) == statekey.Signs(y))
}

func checkPrefix[S comparable](full, kept *Steps[S], check bool) error {
	if err := full.validateStates(check); err != nil {
		return err
	}
	if err := kept.validateStates(check); err != nil {
		return err
	}
	if len(kept.edges) > len(full.edges) {
		return fmt.Errorf("protocol: reduction added steps")
	}
	for i, e := range kept.edges {
		f := full.edges[i]
		if f.action != e.action || f.required != e.required || !sameState(f.state, e.state, check) {
			return fmt.Errorf("protocol: reduction changed step %v", Step{e.action, i})
		}
	}
	if len(kept.edges) < len(full.edges) && !kept.required {
		return fmt.Errorf("protocol: reduction must retain a required step")
	}
	return nil
}

// successor finds the unique offer matching step. It reports ambiguous
// when several matching offers lead to different states.
func successor[S comparable](steps Steps[S], step edge[S], want S, exact, check bool) (result S, found, ambiguous bool) {
	for _, e := range steps.edges {
		if e.action != step.action || e.required != step.required || exact && !sameState(e.state, want, check) {
			continue
		}
		if exact {
			return e.state, true, false
		}
		if found && !sameState(result, e.state, check) {
			return result, false, true
		}
		result, found = e.state, true
	}
	return result, found, false
}
