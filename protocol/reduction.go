package protocol

import "fmt"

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
			var want S
			ok := true
			if join != nil {
				want, ok = join(a.state, b.state)
			}
			left, ok1, ambiguous1 := successor(ab, b, want, join != nil)
			right, ok2, ambiguous2 := successor(ba, a, want, join != nil)
			if ambiguous1 {
				return pairs, fmt.Errorf("after %v: protocol: repeated action %q requires a join function", Step{a.action, i}, b.action)
			}
			if ambiguous2 {
				return pairs, fmt.Errorf("after %v: protocol: repeated action %q requires a join function", Step{b.action, n + j}, a.action)
			}
			if !ok || !ok1 || !ok2 || left != right {
				return pairs, fmt.Errorf("protocol: %v and %v do not commute", Step{a.action, i}, Step{b.action, n + j})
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

func checkPrefix[S comparable](full, kept *Steps[S]) error {
	if len(kept.edges) > len(full.edges) {
		return fmt.Errorf("protocol: reduction added steps")
	}
	for i, e := range kept.edges {
		if full.edges[i] != e {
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
		if e.action != step.action || e.required != step.required || exact && e.state != want {
			continue
		}
		if found && result != e.state {
			return result, false, true
		}
		result, found = e.state, true
	}
	return result, found, false
}
