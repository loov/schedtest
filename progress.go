package schedtest

import (
	"fmt"
	"slices"
)

// ProgressError describes a terminal violation or a prefix followed by
// one turn around a cycle in which the predicate never holds.
type ProgressError struct{ CycleStart int }

// Error distinguishes an unsatisfied terminal state from a cycle and
// identifies the start of the cycle.
func (e ProgressError) Error() string {
	if e.CycleStart < 0 {
		return "eventual condition unmet at terminal state"
	}
	return fmt.Sprintf("eventual condition unmet in cycle starting after %d steps", e.CycleStart)
}

// edge records a choice and the vertex it reaches.
type edge struct {
	to     int
	choice Choice
}

// vertex keeps a predecessor for reconstructing the path and outgoing choices
// for finding cycles.
type vertex struct {
	from  int
	via   Choice
	edges []edge
}

// progress searches paths on which Eventually has never held. Reaching the
// same state on a satisfied path must not prune them.
func (m Machine[Snapshot]) progress(o Options) (path []Choice, err error) {
	defer catchPanic(&err)
	if m.Eventually(m.Initial) {
		return nil, nil
	}
	graph := []vertex{{from: -1}}
	states := []Snapshot{m.Initial}
	ids := map[Snapshot]int{m.Initial: 0}
	for i := 0; i < len(states); i++ {
		s := states[i]
		for _, a := range m.offers(s) {
			for v := range a.count {
				c := a.choice
				c.Variant = v
				next := m.Resume(s, c)
				id := -1
				if !m.Eventually(next) {
					var found bool
					id, found = ids[next]
					if !found {
						id = len(states)
						ids[next] = id
						states = append(states, next)
						graph = append(graph, vertex{from: i, via: c})
					}
				}
				// Keep exits for fairness even when they satisfy the predicate.
				graph[i].edges = append(graph[i].edges, edge{id, c})
			}
		}
		if len(graph[i].edges) == 0 {
			return prefix(graph, i), ProgressError{-1}
		}
	}
	var cycle []Choice
	start := -1
	components(graph, func(ids []int) bool {
		cycle = cycleWitness(graph, ids, o.WeakFair)
		if len(cycle) == 0 {
			return false
		}
		start = ids[0]
		return true
	})
	if start < 0 {
		return nil, nil
	}
	path = prefix(graph, start)
	return append(path, cycle...), ProgressError{len(path)}
}

// offers lists enabled actor choices and any available clock advance.
func (m Machine[Snapshot]) offers(s Snapshot) []alternative {
	var out []alternative
	for actor := range m.Actors {
		label, n := m.Offer(s, actor)
		if n < 0 {
			panic("negative variant count")
		}
		if n > 0 {
			out = append(out, alternative{Choice{Actor: actor, Label: label}, n})
		}
	}
	if m.Delay != nil {
		if d := m.Delay(s); d > 0 {
			out = append(out, alternative{Choice{Actor: -1, Delay: d}, 1})
		}
	}
	return out
}

// prefix follows predecessor links to recover the choices from the initial
// state to vertex i.
func prefix(g []vertex, i int) []Choice {
	var path []Choice
	for ; g[i].from >= 0; i = g[i].from {
		path = append(path, g[i].via)
	}
	slices.Reverse(path)
	return path
}

// components visits strongly connected components with Tarjan's algorithm,
// ignoring exits that satisfy Eventually.
func components(g []vertex, accept func([]int) bool) {
	index := make([]int, len(g))
	low := make([]int, len(g))
	active := make([]bool, len(g))
	var stack []int
	seq := 0
	var visit func(int) bool
	visit = func(v int) bool {
		seq++
		index[v] = seq
		low[v] = seq
		stack = append(stack, v)
		active[v] = true
		for _, e := range g[v].edges {
			w := e.to
			if w < 0 {
				continue
			}
			if index[w] == 0 {
				if visit(w) {
					return true
				}
				low[v] = min(low[v], low[w])
			} else if active[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] == index[v] {
			j := len(stack)
			for {
				j--
				active[stack[j]] = false
				if stack[j] == v {
					break
				}
			}
			if accept(stack[j:]) {
				return true
			}
			stack = stack[:j]
		}
		return false
	}
	visit(0)
}

// cycleWitness builds a cycle in the component or returns nil if no cycle
// satisfies the requested fairness rule.
func cycleWitness(g []vertex, ids []int, fair bool) []Choice {
	inside := map[int]bool{}
	for _, v := range ids {
		inside[v] = true
	}
	enabled := map[int]int{}
	internal := map[int]bool{}
	for _, v := range ids {
		offered := map[int]bool{}
		for _, e := range g[v].edges {
			id := e.choice.Actor
			if !offered[id] {
				enabled[id]++
				offered[id] = true
			}
			if inside[e.to] {
				internal[id] = true
			}
		}
	}
	if len(internal) == 0 {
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
	// Include a transition for every actor enabled throughout the SCC.
	at := ids[0]
	var cycle []Choice
	move := func(target int) {
		if target == at {
			return
		}
		queue := []int{at}
		prev := map[int]vertex{at: {from: -1}}
		for len(queue) > 0 {
			v := queue[0]
			queue = queue[1:]
			if v == target {
				break
			}
			for _, e := range g[v].edges {
				if _, ok := prev[e.to]; !ok && inside[e.to] {
					prev[e.to] = vertex{from: v, via: e.choice}
					queue = append(queue, e.to)
				}
			}
		}
		offset := len(cycle)
		for v := target; v != at; v = prev[v].from {
			cycle = append(cycle, prev[v].via)
		}
		slices.Reverse(cycle[offset:])
		at = target
	}
	for _, v := range ids {
		move(v)
		for _, e := range g[v].edges {
			id := e.choice.Actor
			if inside[e.to] && (len(cycle) == 0 || fair && enabled[id] == len(ids)) {
				move(v)
				cycle = append(cycle, e.choice)
				at = e.to
				delete(enabled, id)
				if !fair {
					move(ids[0])
					return cycle
				}
			}
		}
	}
	move(ids[0])
	return cycle
}

// progressReplay checks whether the path ends in a terminal state or a
// qualifying cycle without ever satisfying Eventually.
func (m Machine[Snapshot]) progressReplay(path []Choice, fair bool) (err error) {
	defer catchPanic(&err)
	s := m.Initial
	states := []Snapshot{s}
	if m.Eventually(s) {
		return nil
	}
	for _, c := range path {
		s = m.Resume(s, c)
		if m.Eventually(s) {
			return nil
		}
		states = append(states, s)
	}
	if len(m.offers(s)) == 0 {
		return ProgressError{-1}
	}
	for j, before := range states[:len(path)] {
		if before != s {
			continue
		}
		if !fair {
			return ProgressError{j}
		}
		counts := map[int]int{}
		for i := j; i < len(path); i++ {
			for _, a := range m.offers(states[i]) {
				counts[a.choice.Actor]++
			}
		}
		for _, c := range path[j:] {
			delete(counts, c.Actor)
		}
		valid := true
		for _, n := range counts {
			if n == len(path)-j {
				valid = false
			}
		}
		if valid {
			return ProgressError{j}
		}
	}
	return nil
}
