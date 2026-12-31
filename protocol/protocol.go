// Package protocol checks finite acyclic protocols by exploring every reachable
// state. Any cycle in the state graph is reported as an error, including a
// transition back to the same state. Use schedtest.Machine for protocols
// whose state graph has cycles.
package protocol

import (
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/statekey"
)

// Model describes a protocol. Next must emit successors in deterministic order.
// Check returns the name of a violated invariant or an empty string.
// Invariant and response names must differ from one another and from
// built-in failures such as "deadlock" and "state limit reached".
//
// The search recurses once per step of the current path, so goroutine stack
// use grows with the longest path in the protocol.
type Model[S comparable] struct {
	Initial  S
	Next     func(S, *Steps[S])
	Check    func(S) string
	Progress []Response[S]
	// Terminal, when supplied, must hold in every state with no successors.
	Terminal func(S) bool
	// Cover requires a witness for each goal across the whole search.
	Cover []Goal[S]
	// Observe runs on newly visited states, excluding restored subgraphs.
	// The path belongs to the search. Copy it before editing or retaining it.
	Observe func(S, []Step)
	// Limit bounds distinct states. Zero allows an unlimited search.
	Limit int
}

// Goal names a read-only predicate that must hold in some reachable state.
type Goal[S comparable] struct {
	Name  string
	Holds func(S) bool
}

// Response requires Then to hold now or later whenever When holds.
// A nil When requires Then at least once from the initial state.
type Response[S comparable] struct {
	Name       string
	When, Then func(S) bool
}

func (p Response[S]) triggered(s S, depth int) bool {
	if p.When == nil {
		return depth == 0
	}
	return p.When(s)
}

// Step identifies one offer by name and position among all offers.
type Step struct {
	Action string
	Index  int
}

// String returns the action name followed by its index in brackets.
func (s Step) String() string { return fmt.Sprintf("%s[%d]", s.Action, s.Index) }

type edge[S comparable] struct {
	state    S
	required bool
	action   string
}

// Steps collects a single state’s outgoing edges. Next may use the
// supplied *Steps only during the call. The search reuses it afterward.
type Steps[S comparable] struct {
	edges    []edge[S]
	required bool
}

// collect reuses the buffer for one state. Whether stuttering is
// permitted depends only on the steps offered for that state.
func (s *Steps[S]) collect(state S, next func(S, *Steps[S])) {
	*s = Steps[S]{edges: s.edges[:0]}
	next(state, s)
}

// Add offers a transition. A state with any required transition cannot
// stutter forever. Otherwise the environment may decline every offer.
func (s *Steps[S]) Add(action string, next S, required bool) {
	s.edges = append(s.edges, edge[S]{next, required, action})
	s.required = s.required || required
}

// Result counts distinct states and transitions and retains a failure path.
type Result struct {
	States, Edges int
	TableBytes    int64 // allocated slot storage for Explore64
	Violation     string
	Path          []Step
	// Covered maps each reached goal to its first witness, including an
	// empty path for a goal reached in the initial state.
	Covered map[string][]Step
}

// Explore checks a model using exact state equality.
func (m Model[S]) Explore() (Result, error) {
	return Explore(m, func(s S) S { return s })
}

// Explore allows a compact, lossless state key. The key must distinguish
// every different state, including history used by the checks. Keys
// must be comparable and contain no NaN. Signed zeroes are distinct.
func Explore[S, K comparable](m Model[S], key func(S) K) (Result, error) {
	if err := m.validate(63); err != nil {
		return Result{}, err
	}
	if key == nil {
		return Result{}, fmt.Errorf("protocol: missing key")
	}
	if statekey.NeedsCheck(reflect.TypeFor[K]()) {
		type signed struct {
			value K
			signs string
		}
		return exploreMap(m, func(s S) signed { k := key(s); return signed{k, statekey.Signs(k)} })
	}
	return exploreMap(m, key)
}

func exploreMap[S, K comparable](m Model[S], key func(S) K) (Result, error) {
	f := func(_ *S, _ K, s *S) K { return key(*s) }
	if len(m.Progress) <= 7 {
		return explore(m, f, make(dictionary[K, uint8]), 0, nil, Stats{}, nil)
	}
	return explore(m, f, make(dictionary[K, uint64]), 0, nil, Stats{}, nil)
}

const (
	deadlockName     = "deadlock"
	invalidKeyName   = "state key must be comparable and contain no NaN"
	stateLimitName   = "state limit reached"
	cycleName        = "cycle in acyclic protocol"
	inconsistentName = "inconsistent successors during replay"
)

func builtIn(name string) bool {
	switch name {
	case deadlockName, invalidKeyName, stateLimitName, cycleName, inconsistentName:
		return true
	}
	return false
}

func (m Model[S]) reserved(name string) bool {
	return builtIn(name) || slices.ContainsFunc(m.Progress, func(p Response[S]) bool { return p.Name == name })
}

func (m Model[S]) validate(limit int) error {
	if m.Next == nil || m.Limit < 0 {
		return fmt.Errorf("protocol: invalid model or state limit")
	}
	if len(m.Progress) > limit {
		return fmt.Errorf("protocol: at most %d progress conditions", limit)
	}
	names := make(map[string]bool)
	for i, p := range m.Progress {
		if p.Name == "" || p.Then == nil {
			return fmt.Errorf("protocol: invalid response %d", i)
		}
		// Witness matches responses by name, so names must be unique and
		// distinct from built-in failures.
		if builtIn(p.Name) {
			return fmt.Errorf("protocol: response %d uses the reserved name %q", i, p.Name)
		}
		if names[p.Name] {
			return fmt.Errorf("protocol: duplicate response %q", p.Name)
		}
		names[p.Name] = true
	}
	clear(names)
	for i, g := range m.Cover {
		if g.Name == "" || g.Holds == nil {
			return fmt.Errorf("protocol: invalid coverage goal %d", i)
		}
		if names[g.Name] {
			return fmt.Errorf("protocol: duplicate coverage goal %q", g.Name)
		}
		names[g.Name] = true
	}
	return nil
}

type dictionary[K comparable, B uint8 | uint64] map[K]B

func (d dictionary[K, B]) get(k K) (B, bool) { v, ok := d[k]; return v, ok }
func (d dictionary[K, B]) set(k K, b B)      { d[k] = b }

func (d dictionary[K, B]) claim(k K, visiting B) (B, bool) {
	old, found := d[k]
	if !found {
		d[k] = visiting
	}
	return old, found
}

type storage[K comparable, B uint8 | uint64] interface {
	claim(K, B) (B, bool)
	get(K) (B, bool)
	set(K, B)
}

func explore[S, K comparable, B uint8 | uint64](m Model[S], key func(*S, K, *S) K, memo storage[K, B], every int, report func(Stats) error, completed Stats, covered map[string][]Step) (Result, error) {
	if len(m.Cover) > 0 && covered == nil {
		covered = make(map[string][]Step)
	}
	pending := slices.DeleteFunc(slices.Clone(m.Cover), func(g Goal[S]) bool { _, ok := covered[g.Name]; return ok })
	r := Result{States: completed.States, Edges: completed.Edges, Covered: covered}
	visiting := B(1) << len(m.Progress)
	all := visiting - 1
	var levels []*Steps[S]
	var path []Step
	fail := func(name string) error {
		r.Violation = name
		r.Path = slices.Clone(path)
		return fmt.Errorf("protocol: %s after %v", name, r.Path)
	}
	check := statekey.NeedsCheck(reflect.TypeFor[K]())
	var visit func(*S, K) (B, error)
	visit = func(s *S, k K) (B, error) {
		if check && !statekey.Valid(k) {
			return 0, fail(invalidKeyName)
		}
		var bits B
		var ok bool
		if m.Limit > 0 && r.States >= m.Limit {
			// Existing states still count for cycle detection at the limit.
			if bits, ok = memo.get(k); !ok {
				return 0, fail(stateLimitName)
			}
		} else {
			bits, ok = memo.claim(k, visiting)
		}
		if ok {
			if bits == visiting {
				return 0, fail(cycleName)
			}
			return bits, nil
		}
		r.States++
		if m.Observe != nil {
			m.Observe(*s, path)
		}
		if m.Check != nil {
			if name := m.Check(*s); name != "" {
				if m.reserved(name) {
					return 0, fmt.Errorf("protocol: invariant uses reserved name %q", name)
				}
				return 0, fail(name)
			}
		}
		if len(pending) > 0 {
			pending = slices.DeleteFunc(pending, func(g Goal[S]) bool {
				if !g.Holds(*s) {
					return false
				}
				covered[g.Name] = slices.Clone(path)
				return true
			})
		}
		depth := len(path)
		if depth == len(levels) {
			levels = append(levels, new(Steps[S]))
		}
		out := levels[depth]
		out.collect(*s, m.Next)
		if len(out.edges) == 0 && m.Terminal != nil && !m.Terminal(*s) {
			return 0, fail(deadlockName)
		}
		// A bit denotes a continuation on which the corresponding response
		// never occurs. A fair stutter is itself such a continuation.
		var missing B
		if !out.required {
			missing = all
		}
		for i := range out.edges {
			e := &out.edges[i]
			r.Edges++
			path = append(path, Step{e.action, i})
			bad, err := visit(&e.state, key(s, k, &e.state))
			if err != nil {
				return 0, err
			}
			path[depth] = Step{}
			path = path[:depth]
			missing |= bad
		}
		for i, p := range m.Progress {
			bit := B(1) << i
			if missing&bit == 0 {
				continue
			}
			if p.Then(*s) {
				missing &^= bit
				continue
			}
			if !p.triggered(*s, depth) {
				continue
			}
			// Reconstruct a failing suffix only on error.
			for out.required {
				prev := len(path)
				for j, e := range out.edges {
					var zero K
					if value, ok := memo.get(key(nil, zero, &out.edges[j].state)); ok && value&bit != 0 {
						path = append(path, Step{e.action, j})
						out.collect(e.state, m.Next)
						break
					}
				}
				if len(path) == prev {
					return 0, fail(inconsistentName)
				}
			}
			return 0, fail(p.Name)
		}
		// Later states can have fewer offers. Once witness reconstruction
		// has finished, release references in the unused tail at this depth.
		clear(out.edges)
		memo.set(k, missing)
		if every > 0 {
			completed.States++
			completed.Edges += len(out.edges)
			if completed.States%every == 0 && report != nil {
				if err := report(completed); err != nil {
					return 0, err
				}
			}
		}
		return missing, nil
	}
	var zero K
	_, err := visit(&m.Initial, key(nil, zero, &m.Initial))
	if err == nil && len(pending) > 0 {
		var names []string
		for _, g := range pending {
			names = append(names, g.Name)
		}
		err = fmt.Errorf("protocol: unreached coverage goals: %s", strings.Join(names, ", "))
	}
	return r, err
}

// Successors enumerates the offers at s in replay order. It panics if
// the model has no Next function.
func (m Model[S]) Successors(s S) iter.Seq2[Step, S] {
	if m.Next == nil {
		panic("protocol: missing Next")
	}
	return func(yield func(Step, S) bool) {
		var out Steps[S]
		out.collect(s, m.Next)
		for i, e := range out.edges {
			if !yield(Step{e.action, i}, e.state) {
				return
			}
		}
	}
}

// Replay validates each selected transition and returns its final state.
func (m Model[S]) Replay(path []Step) (S, error) {
	s := m.Initial
	if m.Next == nil && len(path) > 0 {
		return s, fmt.Errorf("protocol: missing Next")
	}
	var out Steps[S]
	for i, p := range path {
		out.collect(s, m.Next)
		if p.Index < 0 || p.Index >= len(out.edges) || out.edges[p.Index].action != p.Action {
			return s, fmt.Errorf("protocol: step %d does not offer %v", i, p)
		}
		s = out.edges[p.Index].state
	}
	return s, nil
}

// Equivalent compares the stutter rule, offer order and successor states.
// Use it to test a reduction against the unreduced transitions.
func (s *Steps[S]) Equivalent(other *Steps[S], equal func(S, S) bool) bool {
	if s.required != other.required || len(s.edges) != len(other.edges) {
		return false
	}
	for i, e := range s.edges {
		if e.action != other.edges[i].action || !equal(e.state, other.edges[i].state) {
			return false
		}
	}
	return true
}
