package search

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// ProgressError describes a path that stops without the predicate ever
// holding, or a prefix followed by one turn around a cycle in which it
// never holds. CycleStart is -1 when the path stops, either at a terminal
// state or where Options.Stutter lets every actor stay idle.
type ProgressError struct{ CycleStart int }

// Error distinguishes a path that stops from a cycle and identifies the
// start of the cycle.
func (e ProgressError) Error() string {
	if e.CycleStart < 0 {
		return "eventual condition unmet at terminal or stuttering state"
	}
	return fmt.Sprintf("eventual condition unmet in cycle starting after %d steps", e.CycleStart)
}

// edge records a choice and the vertex it reaches.
type edge struct {
	to     int
	choice Choice
}

// A vertex retains outgoing choices only while its component is open.
// Edges leaving the component still matter for weak fairness.
type vertex struct {
	edges []edge
}

// The serial search keeps safety visits in the position table too.
// The initial vertex is on the stack before any transition reaches it.
const (
	safetyOnly    = -2
	unclaimedRoot = -3
)

// progressSearch runs Tarjan's algorithm on paths that have never met
// Eventually. Stack positions double as discovery numbers. A popped
// position can be reused because edges to closed components use -1.
type progressSearch[S comparable] struct {
	*traversal[S]
	safetyChecked bool
	position      map[S]int
	states        []S
	stack         []vertex
}

// progress checks safety alongside Eventually unless a previous walk
// already checked safety. Parallel workers have no common DFS stack,
// so they check safety first.
func (x *traversal[S]) progress(safetyChecked bool) (err error) {
	defer func() { x.stats.Complete = err == nil }()
	defer CatchPanic(&err)
	if x.machine.Eventually(x.machine.Initial) {
		if safetyChecked {
			return nil
		}
		return x.walk()
	}
	p := progressSearch[S]{traversal: x, safetyChecked: safetyChecked, position: x.progressSeen}
	if p.position == nil {
		p.position = make(map[S]int, x.opts.ExpectedStates)
	}
	_, err = p.visitPending(x.machine.Initial)
	return err
}

func (p *progressSearch[S]) visitPending(state S) (int, error) {
	i := len(p.stack)
	if i == 0 && !p.safetyChecked && p.progressSeen != nil {
		p.position[state] = unclaimedRoot
	} else {
		p.position[state] = i
	}
	p.states = append(p.states, state)
	// Reuse the edge buffer at this depth on acyclic paths.
	if i < cap(p.stack) {
		p.stack = p.stack[:i+1]
		p.stack[i].edges = p.stack[i].edges[:0]
	} else {
		p.stack = append(p.stack, vertex{})
	}
	low := i
	cyclic := false
	var ready [8]Alternative
	var offers []Alternative
	if p.safetyChecked {
		offers = p.machine.appendOffers(ready[:0], &state)
	} else {
		var err error
		if offers, err = p.machine.expand(ready[:0], &state); err != nil {
			return 0, err
		}
	}
	if len(offers) == 0 || p.opts.canStutter(offers) {
		return 0, ProgressError{-1}
	}
	fair := p.opts.WeakFair || len(p.opts.FairActions) > 0
	if fair {
		p.stack[i].edges = slices.Grow(p.stack[i].edges, len(offers))
	}
	for _, a := range offers {
		for v := range a.Count {
			c := a.Choice
			c.Variant = v
			if p.safetyChecked {
				if len(p.path) >= p.opts.MaxSteps {
					return 0, PathLimit(p.opts.MaxSteps)
				}
				p.path = append(p.path, c)
			} else if ok, err := p.beginStep(c); !ok {
				// Explore rejects budgets with Eventually. Stopping here
				// would leave the path one step short.
				if err == nil {
					err = errors.New("schedtest: progress search cannot stop early")
				}
				return 0, err
			}
			next := p.machine.Resume(state, c)
			known := true
			if !p.safetyChecked {
				if err := p.machine.checkStep(state, c, next); err != nil {
					return 0, err
				}
				_, _, known = p.claim(next, 0)
			}
			to, visited := p.position[next]
			switch {
			case visited && to != safetyOnly:
				if to >= 0 {
					low = min(low, to)
					cyclic = cyclic || to == i
				}
				if !p.safetyChecked {
					p.finish()
				}
			case p.machine.Eventually(next):
				to = -1
				p.position[next] = -1
				// Continue checking safety even after progress. A state
				// seen only in this suffix is still new to visitPending.
				if !known {
					if _, err := p.visit(next, 0, 0); err != nil {
						return 0, err
					}
				} else if !p.safetyChecked {
					p.finish()
				}
			default:
				child, err := p.visitPending(next)
				if err != nil {
					return 0, err
				}
				low = min(low, child)
				to = p.position[next]
			}
			if fair || to >= 0 {
				p.stack[i].edges = append(p.stack[i].edges, edge{to, c})
			}
			p.path = p.path[:len(p.path)-1]
		}
	}
	if low == i {
		if cyclic || len(p.stack) > i+1 {
			ids := make([]int, len(p.stack)-i)
			for j := range ids {
				ids[j] = i + j
			}
			if cycle := p.witness(ids); len(cycle) > 0 {
				start := len(p.path)
				p.counted = true
				p.path = append(p.path, cycle...)
				return 0, ProgressError{start}
			}
		}
		for _, s := range p.states[i:] {
			p.position[s] = -1
		}
		p.states, p.stack = p.states[:i], p.stack[:i]
	}
	return low, nil
}

// offers lists enabled actor choices and any available clock advance.
func Offers[Snapshot comparable](m *Machine[Snapshot], s Snapshot) []Alternative {
	return m.appendOffers(nil, &s)
}

// expand appends the choices offered in s and runs Terminal if there are none.
// The searches and the replay share it, so a schedule that ends in s also
// reproduces a failure of the callbacks that find the next step.
func (m *Machine[Snapshot]) expand(out []Alternative, s *Snapshot) ([]Alternative, error) {
	n := len(out)
	out = m.appendOffers(out, s)
	if len(out) == n && m.Terminal != nil {
		return out, m.Terminal(*s)
	}
	return out, nil
}

// A nonpositive Delay offers no clock step.
func sameClockStep(a, b time.Duration) bool {
	return max(a, 0) == max(b, 0)
}

func (m *Machine[Snapshot]) appendOffers(out []Alternative, s *Snapshot) []Alternative {
	for actor := range m.Actors {
		label, n := m.Offer(*s, actor)
		if n < 0 {
			negativeCount(actor)
		}
		if n > 0 {
			out = append(out, Alternative{Choice{Actor: actor, Label: label}, n})
		}
	}
	if m.Delay != nil {
		if d := m.Delay(*s); d > 0 {
			out = append(out, Alternative{Choice{Actor: -1, Delay: d}, 1})
		}
	}
	return out
}

// A fairness callback can panic while inspecting any vertex in the
// component. Replay asks it only on a cycle, so visit all the vertices.
func (p *progressSearch[S]) witness(ids []int) []Choice {
	defer func() {
		if v := recover(); v != nil {
			p.counted = true
			p.path = append(p.path, cycleWitness(p.stack, ids, Options{}, true)...)
			panic(v)
		}
	}()
	return cycleWitness(p.stack, ids, p.opts, false)
}

// cycleWitness builds a cycle in the component or returns nil if no cycle
// satisfies the requested fairness rule.
func cycleWitness(g []vertex, ids []int, o Options, visitAll bool) []Choice {
	fair := o.WeakFair || len(o.FairActions) > 0
	inside := map[int]bool{}
	for _, v := range ids {
		inside[v] = true
	}
	enabled := map[int]int{}
	internal := map[int]bool{}
	hasEdge := false
	for _, v := range ids {
		offered := map[int]bool{}
		for _, e := range g[v].edges {
			within := inside[e.to]
			hasEdge = hasEdge || within
			o.obligations(e.choice, func(id int) {
				if !offered[id] {
					enabled[id]++
					offered[id] = true
				}
				if within {
					internal[id] = true
				}
			})
		}
	}
	if !hasEdge {
		return nil
	}
	if fair {
		for id, n := range enabled {
			if n == len(ids) && !internal[id] {
				return nil
			}
		}
	}
	// Visiting every vertex demonstrates each temporary disablement.
	// Include a step for every obligation enabled throughout the SCC.
	at := ids[0]
	var cycle []Choice
	move := func(target int) {
		if target == at {
			return
		}
		queue := []int{at}
		prev := map[int]edge{at: {to: -1}}
		for head := 0; head < len(queue); head++ {
			v := queue[head]
			if v == target {
				break
			}
			for _, e := range g[v].edges {
				if _, ok := prev[e.to]; !ok && inside[e.to] {
					prev[e.to] = edge{to: v, choice: e.choice}
					queue = append(queue, e.to)
				}
			}
		}
		offset := len(cycle)
		for v := target; v != at; v = prev[v].to {
			cycle = append(cycle, prev[v].choice)
		}
		slices.Reverse(cycle[offset:])
		at = target
	}
	for _, v := range ids {
		move(v)
		for _, e := range g[v].edges {
			if !inside[e.to] {
				continue
			}
			take := len(cycle) == 0
			o.obligations(e.choice, func(id int) {
				if enabled[id] == len(ids) {
					take = true
					delete(enabled, id)
				}
			})
			if take {
				move(v)
				cycle = append(cycle, e.choice)
				at = e.to
				if !fair && !visitAll {
					move(ids[0])
					return cycle
				}
			}
		}
	}
	move(ids[0])
	return cycle
}

// progressEnd checks the end of a path on which Eventually never held.
func (m *Machine[Snapshot]) progressEnd(path []Choice, states []Snapshot, o Options) error {
	s := states[len(path)]
	if available := Offers(m, s); len(available) == 0 || o.canStutter(available) {
		return ProgressError{-1}
	}
	// If the longest cycle is unfair, the missed obligation was enabled
	// throughout every shorter suffix and was never taken there either.
	start := slices.Index(states[:len(path)], s)
	if start < 0 {
		return nil
	}
	if !o.WeakFair && len(o.FairActions) == 0 {
		return ProgressError{start}
	}

	// Count consecutive states starting at the first state of the
	// cycle. Several offers can enable the same obligation.
	counts := make(map[int]int)
	var offers []Alternative
	for i, state := range states[start:len(path)] {
		offers = m.appendOffers(offers[:0], &state)
		for _, a := range offers {
			if len(o.FairActions) == 0 {
				counts[a.Choice.Actor]++
				continue
			}
			for v := range a.Count {
				a.Choice.Variant = v
				o.obligations(a.Choice, func(id int) {
					if counts[id] == i {
						counts[id]++
					}
				})
			}
		}
	}
	for _, c := range path[start:] {
		o.obligations(c, func(id int) { delete(counts, id) })
	}
	for _, n := range counts {
		if n == len(path)-start {
			return nil
		}
	}
	return ProgressError{start}
}

// Action matches scheduled steps, including individual Choose outcomes.
// A step can belong to more than one action. The predicate must be pure.
type Action func(Choice) bool

// Enabled reports whether any choice available in state matches action.
// It includes clock advances and does not execute the operation.
func (m Machine[S]) Enabled(state S, action Action) bool {
	for _, a := range Offers(&m, state) {
		for v := range a.Count {
			a.Choice.Variant = v
			if action(a.Choice) {
				return true
			}
		}
	}
	return false
}

// obligations uses actor numbers, including -1 for time, and reserves
// lower numbers for explicit actions. Both fairness rules can apply.
func (o *Options) obligations(c Choice, visit func(int)) {
	if o.WeakFair {
		visit(c.Actor)
	}
	for i, action := range o.FairActions {
		if action.matches(c) {
			visit(-2 - i)
		}
	}
}

// A fairness panic needs the cycle witness and the callback that raised it.
type fairPanic struct{ value any }

func (a Action) matches(c Choice) bool {
	defer func() {
		if v := recover(); v != nil {
			panic(fairPanic{v})
		}
	}()
	return a(c)
}

func progressFailure(err error) bool {
	// A callback can panic with a ProgressError as its payload.
	if p, ok := Find[*PanicFailure](err); ok {
		return p.fairAction
	}
	return Has[ProgressError](err)
}
