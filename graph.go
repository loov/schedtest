package schedtest

import (
	"fmt"
	"io"
	"strconv"

	"github.com/loov/layout"
	"github.com/loov/layout/format/svg"
)

// StateGraph records a bounded view of a serial value search. Equal
// snapshots share one node. Limit bounds recorded transitions, not the
// search. Zero selects 128. Use one graph per concurrent search.
type StateGraph struct {
	Limit     int
	Truncated bool
	states    int
	edges     []stateEdge
}

// stateEdge records the choice connecting two graph nodes and whether it lies
// on the failing path.
type stateEdge struct {
	from, to int
	choice   Choice
	failing  bool
}

// States is the number of distinct snapshots drawn.
func (g *StateGraph) States() int { return g.states }

// Transitions is the number of distinct recorded edges.
func (g *StateGraph) Transitions() int { return len(g.edges) }

// recordGraph wraps Resume to record distinct transitions up to the graph
// limit without cutting off the search.
func recordGraph[S comparable](m Machine[S], g *StateGraph) Machine[S] {
	limit := g.Limit
	if limit == 0 {
		limit = 128
	}
	*g = StateGraph{Limit: g.Limit, states: 1}
	ids := map[S]int{m.Initial: 0}
	seen := make(map[stateEdge]bool)
	resume := m.Resume
	m.Resume = func(s S, c Choice) S {
		next := resume(s, c)
		if g.Truncated {
			return next
		}
		// Resume may start from a state that no recorded edge produced.
		// Give it its own node rather than drawing the edge from start.
		from, known := ids[s]
		id, ok := ids[next]
		if known && ok && seen[stateEdge{from: from, to: id, choice: c}] {
			return next
		}
		if len(g.edges) >= limit {
			g.Truncated = true
			return next
		}
		if !known {
			from = len(ids)
			ids[s] = from
			g.states++
		}
		if id, ok = ids[next]; !ok {
			id = len(ids)
			ids[next] = id
			g.states++
		}
		e := stateEdge{from: from, to: id, choice: c}
		seen[e] = true
		g.edges = append(g.edges, e)
		return next
	}
	return m
}

// highlight marks the recorded portion of a failing path starting at the
// initial node.
func (g *StateGraph) highlight(path []Choice) {
	current := 0
	for _, c := range path {
		found := false
		for i, e := range g.edges {
			if e.from == current && e.choice == c {
				g.edges[i].failing = true
				current = e.to
				found = true
				break
			}
		}
		if !found {
			return
		}
	}
}

// WriteSVG draws the recorded graph. Red edges show the original failing
// path up to the recording limit, before schedule minimization.
func (g *StateGraph) WriteSVG(w io.Writer) error {
	if g == nil || g.states == 0 {
		return nil
	}
	diagram := layout.NewDigraph()
	diagram.Node("0").Label = "start"
	for _, e := range g.edges {
		edge := layout.NewEdge(diagram.Node(strconv.Itoa(e.from)), diagram.Node(strconv.Itoa(e.to)))
		edge.Directed = true
		diagram.AddEdge(edge)
		edge.Label = e.choice.String()
		if e.failing {
			edge.LineColor = layout.RGB{R: 185, G: 40, B: 44}
			edge.FontColor = edge.LineColor
			edge.LineWidth = 2 * layout.Point
		}
	}
	result, err := layout.Hierarchical(diagram, layout.Options{})
	if err != nil {
		return fmt.Errorf("layout state graph: %w", err)
	}
	return svg.Write(w, result)
}
