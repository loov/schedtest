package schedtest

import (
	"fmt"
	"io"

	"github.com/loov/layout"
	"github.com/loov/layout/format/svg"
)

// WaitEdge links a blocked actor to a synchronization object. AcquiredBy
// is the last observed acquirer of a held mutex, or -1 if unknown. Go
// allows another goroutine to unlock it.
type WaitEdge struct {
	Actor               int
	Resource, Operation string
	AcquiredBy          int
	Since, LastNotify   int
}

func (e WaitEdge) String() string {
	text := fmt.Sprintf("actor %d → %s %s", e.Actor, e.Operation, e.Resource)
	if e.AcquiredBy >= 0 {
		text += fmt.Sprintf(" → last acquired by actor %d", e.AcquiredBy)
	}
	if e.Since != 0 {
		text += fmt.Sprintf(" since step %d", e.Since)
		if e.LastNotify < e.Since {
			text += " (no signal or broadcast since wait)"
		} else {
			text += fmt.Sprintf(" (last notification at step %d)", e.LastNotify)
		}
	}
	return text
}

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
