package object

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
type Shrink[C, I comparable] struct {
	Config func(C) []C
	Input  func(I) []I
}

// Minimize searches c and tries up to 256 smaller cases if it fails.
// It returns a case and the error from that case, including the reduced
// schedule. The input is left intact. A successful search returns c and nil.
func (spec Spec[C, S, I, O]) Minimize(c Case[C, I], opts schedtest.Options, shrink Shrink[C, I]) (Case[C, I], error) {
	if opts.Schedule != "" || opts.Checkpoint != nil || opts.Graph != nil || opts.Replay {
		return c, fmt.Errorf("object: minimization requires a fresh search without a graph or replay")
	}
	run := func(x Case[C, I]) error {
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
	for budget := 256; budget > 0; {
		changed := false
		for candidate := range shrink.smaller(c) {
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

func without[T any](xs []T, i int) []T {
	return slices.Delete(slices.Clone(xs), i, i+1)
}

func (shrink Shrink[C, I]) smaller(c Case[C, I]) iter.Seq[Case[C, I]] {
	return func(yield func(Case[C, I]) bool) {
		if len(c.Actors) > 1 {
			for i := range c.Actors {
				if !yield(Case[C, I]{c.Config, without(c.Actors, i)}) {
					return
				}
			}
		}
		for i, script := range c.Actors {
			replace := func(next Script[I]) bool {
				actors := slices.Clone(c.Actors)
				actors[i] = next
				return yield(Case[C, I]{c.Config, actors})
			}
			if len(script) > 1 {
				for j := range script {
					if !replace(without(script, j)) {
						return
					}
				}
			}
			for j, inputs := range script {
				set := func(values []I) bool {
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
				if x != c.Config && !yield(Case[C, I]{x, c.Actors}) {
					return
				}
			}
		}
	}
}
