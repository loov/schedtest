// Package protocol checks finite acyclic protocols by exploring every reachable
// state. Use schedtest.Machine for protocols with non-stuttering cycles.
package protocol

import (
	"fmt"
	"slices"
)

// Model describes a protocol. Next must emit successors in deterministic order.
// Check returns the name of a violated invariant or an empty string.
type Model[S comparable] struct {
	Initial  S
	Next     func(S, *Steps[S])
	Check    func(S) string
	Progress []Response[S]
	// Observe receives the first path to each state. Copy the path to retain it.
	Observe func(S, []Step)
	// Limit bounds distinct states. Zero allows an unlimited search.
	Limit int
}

// Response requires Then to hold now or later whenever When holds.
// A nil When requires Then at least once from the initial state.
type Response[S comparable] struct {
	Name       string
	When, Then func(S) bool
}

type Step struct {
	Action string
	Index  int
}

func (s Step) String() string { return fmt.Sprintf("%s[%d]", s.Action, s.Index) }

type edge[S comparable] struct {
	state  S
	action string
}
type Steps[S comparable] struct {
	edges    []edge[S]
	required bool
}

// Add offers a transition. A state with any required transition cannot
// stutter forever. Otherwise the environment may decline every offer.
func (s *Steps[S]) Add(action string, next S, required bool) {
	s.edges = append(s.edges, edge[S]{next, action})
	s.required = s.required || required
}

type Result struct {
	States, Edges int
	Violation     string
	Path          []Step
}

// Explore checks a model using exact state equality.
func (m Model[S]) Explore() (Result, error) {
	return Explore(m, func(s S) S { return s })
}

// Explore allows a compact, lossless state key. The key must distinguish
// every different state, including history used by the checks.
func Explore[S, K comparable](m Model[S], key func(S) K) (Result, error) {
	var r Result
	if len(m.Progress) > 63 {
		return r, fmt.Errorf("protocol: at most 63 progress conditions")
	}
	const visiting uint64 = 1 << 63
	all := uint64(1)<<len(m.Progress) - 1
	memo := make(map[K]uint64)
	var levels []*Steps[S]
	var path []Step
	fail := func(name string) error {
		r.Violation = name
		r.Path = slices.Clone(path)
		return fmt.Errorf("protocol: %s after %v", name, r.Path)
	}
	var visit func(S) (uint64, error)
	visit = func(s S) (uint64, error) {
		k := key(s)
		if bits, ok := memo[k]; ok {
			if bits == visiting {
				return 0, fail("cycle in acyclic protocol")
			}
			return bits, nil
		}
		if m.Limit > 0 && r.States >= m.Limit {
			return 0, fail("state limit reached")
		}
		memo[k] = visiting
		r.States++
		if m.Observe != nil {
			m.Observe(s, path)
		}
		if m.Check != nil {
			if name := m.Check(s); name != "" {
				return 0, fail(name)
			}
		}
		depth := len(path)
		if depth == len(levels) {
			levels = append(levels, new(Steps[S]))
		}
		out := levels[depth]
		out.edges = out.edges[:0]
		out.required = false
		m.Next(s, out)
		// A bit denotes a continuation on which the corresponding response
		// never occurs. A fair stutter is itself such a continuation.
		var missing uint64
		if !out.required {
			missing = all
		}
		for i, e := range out.edges {
			r.Edges++
			path = append(path, Step{e.action, i})
			bad, err := visit(e.state)
			if err != nil {
				return 0, err
			}
			path = path[:depth]
			missing |= bad
		}
		for i, p := range m.Progress {
			bit := uint64(1) << i
			if missing&bit == 0 {
				continue
			}
			if p.Then(s) {
				missing &^= bit
				continue
			}
			if p.When == nil && depth != 0 || p.When != nil && !p.When(s) {
				continue
			}
			// Reconstruct a failing suffix only on error.
			for out.required {
				for j, e := range out.edges {
					if memo[key(e.state)]&bit != 0 {
						path = append(path, Step{e.action, j})
						out = levels[len(path)]
						out.edges = out.edges[:0]
						out.required = false
						m.Next(e.state, out)
						break
					}
				}
			}
			return 0, fail(p.Name)
		}
		memo[k] = missing
		return missing, nil
	}
	_, err := visit(m.Initial)
	return r, err
}

// Replay validates each selected transition and returns its final state.
func (m Model[S]) Replay(path []Step) (S, error) {
	s := m.Initial
	for i, p := range path {
		var out Steps[S]
		m.Next(s, &out)
		if p.Index < 0 || p.Index >= len(out.edges) || out.edges[p.Index].action != p.Action {
			return s, fmt.Errorf("protocol: step %d does not offer %v", i, p)
		}
		s = out.edges[p.Index].state
	}
	return s, nil
}
