package schedtest

import (
	"fmt"
	"math/bits"
	"reflect"
	"strings"

	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/internal/statekey"
)

// Operation records a completed call. Start and End are event positions
// on one timeline. An end at the next start precedes that operation.
type Operation[Input any, Output comparable] struct {
	Start, End int
	Input      Input
	Output     Output
}

var errReferenceState = fmt.Errorf("schedtest: reference state must be comparable and contain no NaN")

// Linearize finds a sequential order of up to 64 completed operations
// consistent with both real time and the observed results. It returns
// indices into history. If no order works, the error wraps a Violation
// and lists the calls that could not continue; use errors.As to tell it
// apart from an error about invalid input. An operation that started and
// has End zero is invalid input, since it may or may not have taken effect.
// The reference step must be
// deterministic and leave its input state unchanged. Reference states and results
// must be comparable, including the values in any interface fields.
// Reference states must also equal themselves. Linearize compares results
// with Go equality, so signed zeros match and NaNs never do. Return the
// bits from math.Float32bits or math.Float64bits to compare exact values.
func Linearize[Reference comparable, Input any, Output comparable](initial Reference, history []Operation[Input, Output], step func(Reference, Input) (Reference, Output)) ([]int, error) {
	if step == nil || len(history) > 64 {
		return nil, fmt.Errorf("schedtest: expected a reference step and up to 64 calls")
	}
	var before [64]uint64
	checkOutput := statekey.NeedsCheck(reflect.TypeFor[Output]())
	for i := range history {
		a := &history[i]
		if checkOutput && !statekey.Comparable(a.Output) {
			return nil, fmt.Errorf("schedtest: output of operation %d must be comparable", i)
		}
		if a.Start != 0 && a.End == 0 {
			// History leaves End zero until the call returns.
			return nil, fmt.Errorf("schedtest: operation %d (%s) started but never ended", i, search.FormatValue("%+v", a.Input))
		}
		if a.Start >= a.End {
			return nil, fmt.Errorf("schedtest: invalid interval for operation %d", i)
		}
		for j := range history {
			if history[j].End <= a.Start {
				before[i] |= 1 << j
			}
		}
	}
	// key identifies a failed ordering by the reference state and the calls still
	// pending.
	type key struct {
		state   Reference
		pending uint64
		signs   string
	}
	check := statekey.NeedsCheck(reflect.TypeFor[Reference]())
	failed := make(map[key]bool)
	order := make([]int, 0, len(history))
	// Keep a deepest dead end as a witness if every order fails.
	var prefix []int
	var stuck key
	var visit func(Reference, uint64) (bool, error)
	visit = func(s Reference, pending uint64) (bool, error) {
		if pending == 0 {
			return true, nil
		}
		k := key{state: s, pending: pending}
		if check {
			k.signs = statekey.Signs(s)
		}
		if failed[k] {
			return false, nil
		}
		for candidates := pending; candidates != 0; candidates &= candidates - 1 {
			i := bits.TrailingZeros64(candidates)
			if before[i]&pending != 0 {
				continue
			}
			next, out := step(s, history[i].Input)
			if check && !statekey.Valid(next) {
				return false, errReferenceState
			}
			if checkOutput && !statekey.Comparable(out) {
				return false, fmt.Errorf("schedtest: reference output for operation %d must be comparable", i)
			}
			if out != history[i].Output {
				continue
			}
			order = append(order, i)
			if ok, err := visit(next, pending&^(1<<i)); ok || err != nil {
				return ok, err
			}
			order = order[:len(order)-1]
		}
		if stuck.pending == 0 || len(order) > len(prefix) {
			prefix = append(prefix[:0], order...)
			stuck = k
		}
		failed[k] = true
		return false, nil
	}
	if check && !statekey.Valid(initial) {
		return nil, errReferenceState
	}
	if ok, err := visit(initial, uint64(1)<<len(history)-1); err != nil {
		return nil, err
	} else if !ok {
		var why strings.Builder
		if len(prefix) > 0 {
			fmt.Fprintf(&why, "after calls %v, ", prefix)
		}
		why.WriteString("no eligible call matches")
		for pending := stuck.pending; pending != 0; pending &= pending - 1 {
			i := bits.TrailingZeros64(pending)
			if before[i]&stuck.pending != 0 {
				continue
			}
			op := history[i]
			_, want := step(stuck.state, op.Input)
			fmt.Fprintf(&why, "\n  call %d (%s) returned %s, expected %s", i,
				search.FormatValue("%+v", op.Input), search.FormatValue("%+v", op.Output), search.FormatValue("%+v", want))
		}
		return nil, fmt.Errorf("%w: %s", Violation("history is not linearizable"), why.String())
	}
	return order, nil
}
