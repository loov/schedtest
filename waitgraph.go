package schedtest

import (
	"fmt"
	"strings"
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

// WaitForDOT writes the observed wait relationships as Graphviz source.
func (f *Failure) WaitForDOT() string {
	var b strings.Builder
	b.WriteString("digraph waits {\n")
	for _, edge := range f.WaitFor {
		fmt.Fprintf(&b, "  %q -> %q [label=%q];\n", actorName(edge.Actor), edge.Resource, edge.Operation)
		if edge.AcquiredBy >= 0 {
			fmt.Fprintf(&b, "  %q -> %q [label=\"acquired by\"];\n", edge.Resource, actorName(edge.AcquiredBy))
		}
	}
	b.WriteString("}\n")
	return b.String()
}
