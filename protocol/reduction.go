package protocol

import (
	"fmt"
	"reflect"

	"github.com/loov/schedtest/internal/statekey"
)

// CheckReduction checks one state's outgoing steps against a reduction
// that keeps a prefix of the original offers. It returns the number of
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
	if !validKey(s) {
		return 0, fmt.Errorf("protocol: state must be comparable and contain no NaN")
	}
	var full, kept Steps[S]
	m.Next(s, &full)
	reduced(s, &kept)
	n := len(kept.edges)
	if err := checkPrefix(&full, &kept); err != nil {
		return 0, err
	}
	if n == len(full.edges) {
		return 0, nil
	}
	if join == nil {
		if err := unique(&full); err != nil {
			return 0, err
		}
	}
	pairs := 0
	var ab, ba, original Steps[S]
	for i, a := range kept.edges {
		ab.edges = ab.edges[:0]
		ab.required = false
		m.Next(a.state, &ab)
		if err := ab.validateStates(); err != nil {
			return pairs, fmt.Errorf("after %v: %w", Step{a.action, i}, err)
		}
		for j, b := range full.edges[n:] {
			ba.edges, original.edges = ba.edges[:0], original.edges[:0]
			ba.required, original.required = false, false
			reduced(b.state, &ba)
			m.Next(b.state, &original)
			if err := checkPrefix(&original, &ba); err != nil {
				return pairs, fmt.Errorf("after %v: %w", Step{b.action, n + j}, err)
			}
			if join == nil {
				if err := unique(&original); err != nil {
					return pairs, fmt.Errorf("after %v: %w", Step{b.action, n + j}, err)
				}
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
				if !validKey(want) {
					return pairs, fmt.Errorf("protocol: join state must be comparable and contain no NaN")
				}
			}
			left, ok1, ambiguous1 := successor(ab, b, want, join != nil)
			right, ok2, ambiguous2 := successor(ba, a, want, join != nil)
			if ambiguous1 {
				return pairs, fmt.Errorf("after %v: protocol: repeated action %q requires a join function", Step{a.action, i}, b.action)
			}
			if ambiguous2 {
				return pairs, fmt.Errorf("after %v: protocol: repeated action %q requires a join function", Step{b.action, n + j}, a.action)
			}
			if !ok1 || !ok2 || !sameState(left, right) {
				return pairs, conflict()
			}
			pairs++
		}
	}
	return pairs, nil
}

// unique rejects repeated actions, which make the commuting successor
// ambiguous without a join function.
func unique[S comparable](steps *Steps[S]) error {
	for i, e := range steps.edges {
		for _, prev := range steps.edges[:i] {
			if e.action == prev.action {
				return fmt.Errorf("protocol: repeated action %q requires a join function", e.action)
			}
		}
	}
	return nil
}

func (s *Steps[S]) validateStates() error {
	if statekey.NeedsCheck(reflect.TypeFor[S]()) {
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
func sameState[S comparable](x, y S) bool {
	return x == y && (!statekey.NeedsCheck(reflect.TypeFor[S]()) || statekey.Signs(x) == statekey.Signs(y))
}

func checkPrefix[S comparable](full, kept *Steps[S]) error {
	if err := full.validateStates(); err != nil {
		return err
	}
	if err := kept.validateStates(); err != nil {
		return err
	}
	if len(kept.edges) > len(full.edges) {
		return fmt.Errorf("protocol: reduction added steps")
	}
	for i, e := range kept.edges {
		f := full.edges[i]
		if f.action != e.action || f.required != e.required || !sameState(f.state, e.state) {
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
func successor[S comparable](steps Steps[S], step edge[S], want S, exact bool) (result S, found, ambiguous bool) {
	for _, e := range steps.edges {
		if e.action != step.action || e.required != step.required || exact && !sameState(e.state, want) {
			continue
		}
		if found && !sameState(result, e.state) {
			return result, false, true
		}
		result, found = e.state, true
	}
	return result, found, false
}
