package structcase

import (
	"encoding/json"
	"flag"
	"os"
	"runtime"
	"testing"
	"unsafe"

	"github.com/loov/schedtest"
)

var graphPathSSA = flag.String("frame-graph", "", "record the reachable graph before timing")

// Discovery order assigns each snapshot an ID independent of its layout.
// Each row has one offer per actor and one target ID per variant. Edges
// into an existing state must agree too, including terminal merges.
func frameStates(b *testing.B, m schedtest.Machine[worldSSA]) []worldSSA {
	type offer struct {
		Label   string
		Targets []int
	}
	var graph [][]offer
	states := []worldSSA{m.Initial}
	seen := map[worldSSA]int{m.Initial: 0}
	steps := 0
	for i := 0; i < len(states); i++ {
		s := states[i]
		row := make([]offer, m.Actors)
		for id := range m.Actors {
			label, n := m.Offer(s, id)
			row[id].Label = label
			for k := range n {
				next := m.Resume(s, schedtest.Choice{Actor: id, Label: label, Variant: k})
				if m.Check != nil {
					if err := m.Check(next); err != nil {
						b.Fatal(err)
					}
				}
				index, ok := seen[next]
				if !ok {
					index = len(states)
					seen[next] = index
					states = append(states, next)
				}
				row[id].Targets = append(row[id].Targets, index)
				steps++
			}
		}
		graph = append(graph, row)
	}
	if steps != stepsSSA {
		b.Fatal(steps, "steps, want", stepsSSA)
	}
	if *graphPathSSA != "" {
		data, err := json.MarshalIndent(graph, "", "  ")
		if err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(*graphPathSSA, data, 0600); err != nil {
			b.Fatal(err)
		}
	}
	return states
}

func BenchmarkFrame(b *testing.B) {
	b.Run(nameSSA, func(b *testing.B) {
		m := machineSSA()
		states := frameStates(b, m)
		b.ReportAllocs()
		for b.Loop() {
			for _, s := range states {
				for id := range m.Actors {
					label, n := m.Offer(s, id)
					for k := range n {
						next := m.Resume(s, schedtest.Choice{Actor: id, Label: label, Variant: k})
						runtime.KeepAlive(next)
					}
				}
			}
		}
		b.ReportMetric(stepsSSA, "steps/op")
		b.ReportMetric(float64(b.Elapsed())/float64(b.N)/stepsSSA, "ns/step")
		b.ReportMetric(float64(unsafe.Sizeof(m.Initial)), "B/snapshot")
		b.ReportMetric(sourceBytesSSA, "B/source")
	})
}

// A smaller key can make exploration cheaper even when a single
// transition takes longer. Include the default visited table and
// invariant checks, starting each exploration from the initial state.
func BenchmarkFrameSearch(b *testing.B) {
	b.Run(nameSSA, func(b *testing.B) {
		m := machineSSA()
		opts := schedtest.Options{}
		first, err := m.Explore(opts)
		if err != nil || !first.Complete || first.Steps != stepsSSA {
			b.Fatal(first, err)
		}
		b.ReportAllocs()
		for b.Loop() {
			got, err := m.Explore(opts)
			if err != nil || got != first {
				b.Fatal(got, err)
			}
		}
		b.ReportMetric(float64(first.States), "states/op")
		b.ReportMetric(float64(first.Runs), "runs/op")
		b.ReportMetric(stepsSSA, "steps/op")
	})
}
