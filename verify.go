package schedtest

import (
	"fmt"
	"maps"
	"reflect"
	"strings"
)

// VerifyReductions compares a finite value search with exhaustive
// execution. By default it checks each available reduction separately.
// Callbacks must be deterministic and may run repeatedly. Only the selected
// search calls Trace.
func VerifyReductions() Option { return func(o *Options) { o.Verify = true } }

func (m Machine[S]) verify(o Options) (Stats, error) {
	if o.MaxRuns > 0 || o.Exhaustive || o.Schedule != "" || *replayFlag != "" || o.Workers > 1 {
		return Stats{}, fmt.Errorf("schedtest: verification requires an unlimited serial value search")
	}
	o.Verify = false
	run := func(opts Options) (map[S]bool, Stats, error) {
		reached := make(map[S]bool)
		copy := m
		copy.Check = func(s S) error {
			reached[s] = true
			if m.Check != nil {
				return m.Check(s)
			}
			return nil
		}
		st, err := copy.Explore(opts)
		return reached, st, err
	}
	full, _, baseline := run(Options{MaxSteps: o.MaxSteps, Exhaustive: true})
	var result Stats
	var failure error
	check := func(name string, opts Options) error {
		got, st, err := run(opts)
		if name == "selected" {
			result, failure = st, err
		}
		if baseline != nil {
			if err == nil {
				return fmt.Errorf("schedtest: %s missed exhaustive failure: %w", name, baseline)
			}
			a, b := baseline, err
			if f, ok := a.(*Failure); ok {
				a = f.Cause
			}
			if f, ok := b.(*Failure); ok {
				b = f.Cause
			}
			// Panic stacks can differ across engines. Compare the panic
			// message, and compare the entire error for ordinary violations.
			message := func(e error) string {
				text := e.Error()
				if strings.HasPrefix(text, "panic: ") {
					text, _, _ = strings.Cut(text, "\n")
				}
				return text
			}
			if reflect.TypeOf(a) != reflect.TypeOf(b) || message(a) != message(b) {
				return fmt.Errorf("schedtest: %s reported a different failure: %w\nexhaustive: %w", name, err, baseline)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("schedtest: %s failed but exhaustive search passed: %w", name, err)
		}
		if opts.Symmetry {
			canonical := func(states map[S]bool) map[S]bool {
				keys := make(map[S]bool)
				for s := range states {
					keys[m.Canonical(s)] = true
				}
				return keys
			}
			got = canonical(got)
			if maps.Equal(got, canonical(full)) {
				return nil
			}
		} else if maps.Equal(got, full) {
			return nil
		}
		return fmt.Errorf("schedtest: %s reached different states from exhaustive search", name)
	}
	if err := check("selected", o); err != nil {
		return result, err
	}
	if !o.Symmetry && !o.PartialOrder && !o.Compact && !o.DynamicOrder {
		if m.Mutation != nil {
			if err := check("compact", Options{Compact: true, MaxSteps: o.MaxSteps}); err != nil {
				return result, err
			}
		}
		o.Trace = nil
		if m.Access != nil && m.Delay == nil && m.Actors <= 64 {
			o.PartialOrder = true
			if err := check("partial order", o); err != nil {
				return result, err
			}
			o.PartialOrder = false
		}
		if m.Delay == nil && m.Actors <= 64 {
			if err := check("dynamic order", Options{DynamicOrder: true, MaxSteps: o.MaxSteps}); err != nil {
				return result, err
			}
		}
		if m.Canonical != nil {
			o.Symmetry = true
			if err := check("symmetry", o); err != nil {
				return result, err
			}
		}
	}
	return result, failure
}
