package linear

import (
	"errors"
	"fmt"
	"iter"
	"math"
	"reflect"
	"slices"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/statekey"
)

// Shrink supplies domain-specific simplifications. Config can reduce a
// capacity or remove initial contents. Input can simplify one argument.
// Return only smaller, valid values, in order of preference.
type Shrink[Config, Input comparable] struct {
	Config func(Config) []Config
	Input  func(Input) []Input
}

// Minimize searches c and tries up to 256 smaller cases if it fails with a
// failure that Failure.Matches can compare.
// It returns a case and the error from that case, including the reduced
// schedule. The input is left intact. A successful search returns c and nil.
// If the initial search stops before completing the requested scope,
// Minimize returns c and an error. A complete preemption bound suffices.
// The trials ignore -schedtest.replay, which holds a schedule for one case. A
// later search of the reduced case replays it.
func (spec Spec[Config, Reference, Input, Output]) Minimize(c Case[Config, Input], opts schedtest.Options, shrink Shrink[Config, Input]) (Case[Config, Input], error) {
	if opts.Schedule != "" || opts.Checkpoint != nil || opts.Graph != nil {
		return c, fmt.Errorf("linear: minimization requires a fresh search without a graph or replay")
	}
	initial, err := spec.plan(c)
	if err != nil {
		return c, err
	}
	run := func(p *Plan[Config, Input]) error {
		m, err := spec.compile(p)
		if err != nil {
			return err
		}
		return command.SearchFresh(func() error {
			stats, err := m.Explore(opts)
			if err == nil && !stats.Complete && !stats.BoundComplete {
				return fmt.Errorf("linear: search incomplete after %d runs", stats.Runs)
			}
			return err
		})
	}
	err = run(initial)
	// A cause that cannot match, such as a step limit or a model
	// limitation, would spend the whole budget on candidates.
	failure, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || !failure.Matches(err) {
		return c, err
	}
	// Compile has validated the inputs and combined repeated choices
	// into a single bit. Drop those copies without spending a search.
	c.Actors = slices.Clone(c.Actors)
	for i, script := range c.Actors {
		c.Actors[i] = slices.Clone(script)
		for j, inputs := range script {
			c.Actors[i][j] = distinctInputs(inputs)
		}
	}
	// Identical actors and repeated shrink results yield the same case
	// more than once. Searches are deterministic, so skip repeats instead
	// of spending budget. The budget keeps this list short.
	seen := []*Plan[Config, Input]{initial}
	for budget := 256; budget > 0; {
		changed := false
		for candidate := range shrink.smaller(c) {
			p, issue := spec.plan(candidate)
			if issue != nil || slices.ContainsFunc(seen, p.equal) {
				continue
			}
			seen = append(seen, p)
			budget--
			trial := run(p)
			if failure.Matches(trial) {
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

// distinctInputs preserves the first occurrence of each choice so the
// input numbers in the failing schedule stay valid. A compiled case has
// at most 64 distinct inputs, even if a call lists many more choices.
func distinctInputs[Input comparable](inputs []Input) []Input {
	for i, input := range inputs {
		if !slices.Contains(inputs[:i], input) {
			continue
		}
		out := slices.Clone(inputs[:i])
		for _, x := range inputs[i+1:] {
			if !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
		return out
	}
	return inputs
}

// Keep the distinctions that Initial and Setup can observe, including
// the sign of zero and the payload of a NaN. Go equality alone would
// spend a trial on every copy of a configuration containing a NaN.
func sameConfig[T comparable](a, b T) bool {
	if !statekey.NeedsCheck(reflect.TypeFor[T]()) {
		return a == b
	}
	return statekey.Comparable(a) && statekey.Comparable(b) &&
		sameValue(reflect.ValueOf(&a).Elem(), reflect.ValueOf(&b).Elem())
}

// sameValue walks addressable copies so it can read narrow numbers in
// their original representation, including in unexported fields.
// Float and Complex widen them, quieting signaling NaNs.
func sameValue(a, b reflect.Value) bool {
	if !a.IsValid() || !b.IsValid() || a.Type() != b.Type() {
		return !a.IsValid() && !b.IsValid()
	}
	switch a.Kind() {
	case reflect.Float32:
		return *(*uint32)(a.Addr().UnsafePointer()) == *(*uint32)(b.Addr().UnsafePointer())
	case reflect.Complex64:
		return *(*[2]uint32)(a.Addr().UnsafePointer()) == *(*[2]uint32)(b.Addr().UnsafePointer())
	case reflect.Float64:
		return math.Float64bits(a.Float()) == math.Float64bits(b.Float())
	case reflect.Complex128:
		x, y := a.Complex(), b.Complex()
		return math.Float64bits(real(x)) == math.Float64bits(real(y)) &&
			math.Float64bits(imag(x)) == math.Float64bits(imag(y))
	case reflect.Interface:
		return sameValue(configElem(a), configElem(b))
	case reflect.Array:
		for i := range a.Len() {
			if !sameValue(a.Index(i), b.Index(i)) {
				return false
			}
		}
	case reflect.Struct:
		for i := range a.NumField() {
			if !sameValue(a.Field(i), b.Field(i)) {
				return false
			}
		}
	default:
		return a.Equal(b)
	}
	return true
}

// An interface element is not addressable. Copy it without converting
// its dynamic type. NewAt permits reading a private interface field.
func configElem(v reflect.Value) reflect.Value {
	if v.IsNil() {
		return reflect.Value{}
	}
	if !v.CanInterface() {
		v = reflect.NewAt(v.Type(), v.Addr().UnsafePointer()).Elem()
	}
	elem := v.Elem()
	dst := reflect.New(elem.Type()).Elem()
	dst.Set(elem)
	return dst
}

// Compare the plan that Setup sees. Earlier calls can make two
// differently ordered lists of choices produce the same mask.
func (p *Plan[Config, Input]) equal(other *Plan[Config, Input]) bool {
	return p.actors == other.actors && p.ends == other.ends && p.choices == other.choices &&
		sameConfig(p.inputs, other.inputs) && sameConfig(p.Config, other.Config)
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
							// Only the replacement can duplicate a choice.
							// Keep its first occurrence, as Compile does.
							if at := slices.Index(inputs, x); at >= 0 {
								drop := max(at, k)
								values = slices.Delete(values, drop, drop+1)
							}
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
				if !sameConfig(x, c.Config) && !yield(Case[Config, Input]{x, c.Actors}) {
					return
				}
			}
		}
	}
}
