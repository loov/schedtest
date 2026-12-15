package schedtest

import (
	"io"

	"github.com/loov/layout"
	"github.com/loov/layout/format/svg"
	"github.com/loov/schedtest/internal/scheduler"
)

// WaitEdge links a blocked actor to a synchronization object. AcquiredBy
// is the last observed acquirer of a held mutex, or -1 if unknown. Go
// allows another goroutine to unlock it.
type WaitEdge = scheduler.WaitEdge

// WriteWaitGraph draws the observed wait relationships as SVG.
// It writes nothing if no waits were observed.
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
		g.Edge(actorName(e.Actor), resource).Label = e.Operation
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
