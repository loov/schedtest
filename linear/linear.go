// Package linear checks concurrent calls for linearizability against a
// sequential specification. Call [Spec.Check] or [Spec.Compile] inside
// schedtest.Run. Only the implementation in [Spec.Setup] runs in the model.
package linear

import (
	"fmt"
	"math/bits"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/statekey"
)

// Script lists one actor's calls. Each call chooses one of its inputs.
// A call's inputs form a set: duplicates collapse, and the choice order
// follows the order in which inputs first appear anywhere in the case,
// not their order in this call.
type Script[Input comparable] [][]Input

// Repeat gives each actor the same choices at every call.
func Repeat[Input comparable](actors, calls int, inputs ...Input) []Script[Input] {
	if actors < 1 || calls < 1 || actors > 64/calls || len(inputs) == 0 {
		panic("linear: expected 1 to 64 calls and at least one input")
	}
	out := make([]Script[Input], actors)
	for i := range out {
		out[i] = make(Script[Input], calls)
		for j := range out[i] {
			out[i][j] = slices.Clone(inputs)
		}
	}
	return out
}

// Case specifies the starting configuration and the calls to explore.
type Case[Config, Input comparable] struct {
	Config Config
	Actors []Script[Input]
}

// Spec compares the results of Setup's calls to Step. Initial builds
// the reference state from the same configuration as the real implementation.
//
// Initial and Step must be deterministic and must not modify their
// arguments or shared state, because the checker calls Step repeatedly
// while searching for a sequential order. Setup must build the same
// object for the same configuration on every run.
type Spec[Config, Reference, Input, Output comparable] struct {
	Model   schedtest.ModelConfig
	Initial func(Config) Reference
	Step    func(Reference, Input) (Reference, Output)
	Setup   func(*schedtest.Scenario, *schedtest.History[Input, Output], *Plan[Config, Input])
}

// Plan is the fixed-size copy of a case passed to Setup.
type Plan[Config, Input comparable] struct {
	Config  Config
	actors  int
	ends    [64]int
	choices [64]uint64
	inputs  [64]Input
}

// Compile prepares all input sequences and interleavings in c.
func (spec Spec[Config, Reference, Input, Output]) Compile(c Case[Config, Input]) (schedtest.Machine[schedtest.ModelState], error) {
	p, err := spec.plan(c)
	if err != nil {
		return schedtest.Machine[schedtest.ModelState]{}, err
	}
	return spec.compile(p)
}

func (spec Spec[Config, Reference, Input, Output]) compile(p *Plan[Config, Input]) (schedtest.Machine[schedtest.ModelState], error) {
	return schedtest.CompileLinearCase(spec.Model, spec.Initial(p.Config), spec.Step, *p, spec.Setup)
}

// Number inputs in first-appearance order across all actors. Each call
// sees a set of those numbers, independent of the order it listed them.
func (spec Spec[Config, Reference, Input, Output]) plan(c Case[Config, Input]) (*Plan[Config, Input], error) {
	if spec.Initial == nil || spec.Setup == nil || spec.Step == nil {
		return nil, fmt.Errorf("linear: missing Initial, Step or Setup")
	}
	p := &Plan[Config, Input]{Config: c.Config, actors: len(c.Actors)}
	if p.actors == 0 {
		return nil, fmt.Errorf("linear: no actors")
	}
	check := statekey.NeedsCheck(reflect.TypeFor[Input]())
	ids := map[Input]int{}
	n := 0
	for i, script := range c.Actors {
		if len(script) == 0 {
			return nil, fmt.Errorf("linear: actor %d has no calls", i)
		}
		for j, inputs := range script {
			if n == 64 {
				return nil, fmt.Errorf("linear: more than 64 calls")
			}
			if len(inputs) == 0 {
				return nil, fmt.Errorf("linear: actor %d call %d has no inputs", i, j)
			}
			for _, input := range inputs {
				if check && !statekey.Comparable(input) {
					return nil, fmt.Errorf("linear: actor %d call %d input must be comparable", i, j)
				}
				id, ok := ids[input]
				if !ok {
					id = len(ids)
					if id == 64 {
						return nil, fmt.Errorf("linear: more than 64 distinct inputs")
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
	return p, nil
}

// Check runs the compiled case as a Go test.
func (spec Spec[Config, Reference, Input, Output]) Check(t *testing.T, c Case[Config, Input], opts schedtest.Options) schedtest.Stats {
	t.Helper()
	m, err := spec.Compile(c)
	if err != nil {
		t.Fatal(err)
	}
	return m.Search(t, opts)
}

// Run registers the case's actors and records each call to apply.
// Call once in Setup after constructing the object from p.Config.
// Actors are named call0, call1 and so on, in script order.
func Run[Config, Input, Output comparable](s *schedtest.Scenario, h *schedtest.History[Input, Output], p *Plan[Config, Input], apply func(Input) Output) {
	for i := 0; i < p.actors; i++ {
		start := 0
		if i > 0 {
			start = p.ends[i-1]
		}
		end := p.ends[i]
		s.Go("call"+strconv.Itoa(i), func(a *schedtest.Actor) {
			for j := start; j < end; j++ {
				mask := p.choices[j]
				n := a.Choose("input", bits.OnesCount64(mask))
				for ; n > 0; n-- {
					mask &= mask - 1
				}
				input := p.inputs[bits.TrailingZeros64(mask)]
				id := h.Begin(input)
				h.End(id, apply(input))
			}
		})
	}
}
