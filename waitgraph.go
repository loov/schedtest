package schedtest

import (
	"io"
	"slices"
	"strings"

	"github.com/loov/layout"
	"github.com/loov/layout/format/svg"
)

// WriteWaitGraph draws the observed wait relationships as SVG.
// It writes nothing if no waits were observed. Nodes use actor indices,
// as in Waits and schedules.
func (f *Failure) WriteWaitGraph(w io.Writer) error {
	if len(f.WaitFor) == 0 {
		return nil
	}
	g := layout.NewDigraph()
	g.RankDir = layout.LeftToRight
	seen := make(map[string]bool)
	for _, e := range f.WaitFor {
		resource := "resource:" + e.Resource
		node := g.Node(resource)
		node.Label = e.Resource
		node.Shape = layout.Box
		// Select cases on one resource share an edge, so list each
		// operation once.
		edge := g.Edge(actorName(e.Actor), resource)
		if !slices.Contains(strings.Split(edge.Label, ", "), e.Operation) {
			edge.Label = strings.TrimPrefix(edge.Label+", "+e.Operation, ", ")
		}
		if e.AcquiredBy >= 0 && !seen[resource] {
			g.Edge(resource, actorName(e.AcquiredBy)).Label = "last acquired by"
			seen[resource] = true
		}
	}
	diagram, err := layout.Hierarchical(g, layout.Options{})
	if err != nil {
		return err
	}
	return svg.Write(w, diagram)
}
