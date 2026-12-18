package linear

import (
	"errors"
	"fmt"
	"iter"
	"slices"

	"github.com/loov/schedtest"
)

// Shrink supplies domain-specific simplifications. Config can reduce a
// capacity or remove initial contents. Input can simplify one argument.
// Return only smaller, valid values, in order of preference.
type Shrink[Config, Input comparable] struct {
	Config func(Config) []Config
	Input  func(Input) []Input
}

// Minimize searches c and tries up to 256 smaller cases if it fails.
// It returns a case and the error from that case, including the reduced
// schedule. The input is left intact. A successful search returns c and nil.
func (spec Spec[Config, Reference, Input, Output]) Minimize(c Case[Config, Input], opts schedtest.Options, shrink Shrink[Config, Input]) (Case[Config, Input], error) {
	if opts.Schedule != "" || opts.Checkpoint != nil || opts.Graph != nil {
		return c, fmt.Errorf("linear: minimization requires a fresh search without a graph or replay")
	}
	run := func(x Case[Config, Input]) error {
		m, err := spec.Compile(x)
		if err != nil {
			return err
		}
		_, err = m.Explore(opts)
		return err
	}
	err := run(c)
	var failure *schedtest.Failure
	if !errors.As(err, &failure) {
		return c, err
	}
	same := func(err error) bool {
		var other *schedtest.Failure
		if !errors.As(err, &other) {
			return false
		}
		if v, ok := errors.AsType[schedtest.Violation](failure.Cause); ok {
			return errors.Is(other.Cause, v)
		}
		switch failure.Cause.(type) {
		case schedtest.Deadlock, schedtest.Fault:
			return errors.Is(other.Cause, failure.Cause)
		}
		return false
	}
	// Identical actors and repeated shrink results yield the same case
	// more than once. Searches are deterministic, so skip repeats instead
	// of spending budget. The key is the %#v text, which every comparable
	// value has.
	seen := map[string]bool{fmt.Sprintf("%#v", c): true}
	for budget := 256; budget > 0; {
		changed := false
		for candidate := range shrink.smaller(c) {
			key := fmt.Sprintf("%#v", candidate)
			if seen[key] {
				continue
			}
			seen[key] = true
			budget--
			trial := run(candidate)
			if same(trial) {
				c, err = candidate, trial
				changed = true
				break
			}
			if budget == 0 {
				break
			}
		}
		if !changed {
			break
		}
	}
	return c, err
}

// without copies xs and removes element i without modifying the original
// script.
func without[T any](xs []T, i int) []T {
	return slices.Delete(slices.Clone(xs), i, i+1)
}

// smaller yields cases with an actor, call or choice removed, then tries
// smaller inputs and configurations.
func (shrink Shrink[Config, Input]) smaller(c Case[Config, Input]) iter.Seq[Case[Config, Input]] {
	return func(yield func(Case[Config, Input]) bool) {
		if len(c.Actors) > 1 {
			for i := range c.Actors {
				if !yield(Case[Config, Input]{c.Config, without(c.Actors, i)}) {
					return
				}
			}
		}
		for i, script := range c.Actors {
			replace := func(next Script[Input]) bool {
				actors := slices.Clone(c.Actors)
				actors[i] = next
				return yield(Case[Config, Input]{c.Config, actors})
			}
			if len(script) > 1 {
				for j := range script {
					if !replace(without(script, j)) {
						return
					}
				}
			}
			for j, inputs := range script {
				set := func(values []Input) bool {
					calls := slices.Clone(script)
					calls[j] = values
					return replace(calls)
				}
				for k, input := range inputs {
					if len(inputs) > 1 && !set(without(inputs, k)) {
						return
					}
					if shrink.Input != nil {
						for _, x := range shrink.Input(input) {
							if x == input {
								continue
							}
							values := slices.Clone(inputs)
							values[k] = x
							if !set(values) {
								return
							}
						}
					}
				}
			}
		}
		if shrink.Config != nil {
			for _, x := range shrink.Config(c.Config) {
				if x != c.Config && !yield(Case[Config, Input]{x, c.Actors}) {
					return
				}
			}
		}
	}
}
