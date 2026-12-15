// Package object tests concurrent calls against a sequential specification.
package object

import (
	"fmt"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

// Script lists one actor's calls. Each call chooses one of its inputs.
type Script[I comparable] [][]I

// Repeat gives each actor the same choices at every call.
func Repeat[I comparable](actors, calls int, inputs ...I) []Script[I] {
	if actors < 1 || calls < 1 || actors > 64/calls || len(inputs) == 0 {
		panic("object: expected 1 to 64 calls and at least one input")
	}
	out := make([]Script[I], actors)
	for i := range out {
		for range calls {
			out[i] = append(out[i], slices.Clone(inputs))
		}
	}
	return out
}

// Case specifies the starting configuration and the calls to explore.
type Case[C, I comparable] struct {
	Config C
	Actors []Script[I]
}

// Spec compares the results of Setup's calls to Step. Initial builds
// the reference state from the same configuration as the real object.
type Spec[C, S, I, O comparable] struct {
	Model   schedtest.ModelConfig
	Initial func(C) S
	Step    func(S, I) (S, O)
	Setup   func(*schedtest.Scenario, *schedtest.History[I, O], *Plan[C, I])
}

// Plan is the fixed-size copy of a case passed to Setup.
type Plan[C, I comparable] struct {
	Config  C
	actors  int
	ends    [64]int
	choices [64]uint64
	inputs  [64]I
}

// Compile prepares all input sequences and interleavings in c.
func (spec Spec[C, S, I, O]) Compile(c Case[C, I]) (schedtest.Machine[schedtest.ModelState], error) {
	var zero schedtest.Machine[schedtest.ModelState]
	if spec.Initial == nil || spec.Setup == nil || spec.Step == nil {
		return zero, fmt.Errorf("object: missing Initial, Step or Setup")
	}
	p := Plan[C, I]{Config: c.Config, actors: len(c.Actors)}
	if p.actors == 0 {
		return zero, fmt.Errorf("object: no actors")
	}
	ids := map[I]int{}
	n := 0
	for i, script := range c.Actors {
		if len(script) == 0 {
			return zero, fmt.Errorf("object: actor %d has no calls", i)
		}
		for _, inputs := range script {
			if n == 64 || len(inputs) == 0 {
				return zero, fmt.Errorf("object: expected at most 64 calls, each with at least one input")
			}
			for _, input := range inputs {
				id, ok := ids[input]
				if !ok {
					id = len(ids)
					if id == 64 {
						return zero, fmt.Errorf("object: more than 64 distinct inputs")
					}
					p.inputs[id] = input
					ids[input] = id
				}
				p.choices[n] |= 1 << id
			}
			n++
		}
		p.ends[i] = n
	}
	return schedtest.CompileLinearCase(spec.Model, spec.Initial(c.Config), spec.Step, p, spec.Setup)
}

// Check runs the compiled case as a Go test.
func (spec Spec[C, S, I, O]) Check(t *testing.T, c Case[C, I], opts schedtest.Options) schedtest.Stats {
	t.Helper()
	m, err := spec.Compile(c)
	if err != nil {
		t.Fatal(err)
	}
	return m.Search(t, opts)
}

// Run registers the case's actors and records each call to apply.
// Call once in Setup after constructing the object from p.Config.
func Run[C, I, O comparable](s *schedtest.Scenario, h *schedtest.History[I, O], p *Plan[C, I], apply func(I) O) {
	for i := 0; i < p.actors; i++ {
		start := 0
		if i > 0 {
			start = p.ends[i-1]
		}
		end := p.ends[i]
		s.Go("call", func(a *schedtest.Actor) {
			for j := start; j < end; j++ {
				mask := p.choices[j]
				count := 0
				for bits := mask; bits != 0; bits &= bits - 1 {
					count++
				}
				n := a.Choose("input", count)
				for ; n > 0; n-- {
					mask &= mask - 1
				}
				k := 0
				for mask&1 == 0 {
					k++
					mask >>= 1
				}
				input := p.inputs[k]
				id := h.Begin(input)
				h.End(id, apply(input))
			}
		})
	}
}
