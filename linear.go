package schedtest

import (
	"fmt"
	"math/bits"
)

// Operation records a completed call. Start and End are event positions
// on one timeline. An end at the next start precedes that operation.
type Operation[I any, O comparable] struct {
	Start, End int
	Input      I
	Output     O
}

// Linearize finds a sequential order of up to 64 completed operations
// consistent with both real time and the observed results. It returns
// indices into history, or a Violation if no order works. The reference
// step must be deterministic and leave its input state unchanged.
func Linearize[S comparable, I any, O comparable](initial S, history []Operation[I, O], step func(S, I) (S, O)) ([]int, error) {
	if step == nil || len(history) > 64 {
		return nil, fmt.Errorf("schedtest: expected a reference step and up to 64 calls")
	}
	var before [64]uint64
	for i, a := range history {
		if a.Start >= a.End {
			return nil, fmt.Errorf("schedtest: invalid interval for operation %d", i)
		}
		for j, b := range history {
			if b.End <= a.Start {
				before[i] |= 1 << j
			}
		}
	}
	type key struct {
		state   S
		pending uint64
	}
	failed := make(map[key]bool)
	order := make([]int, 0, len(history))
	var visit func(S, uint64) bool
	visit = func(s S, pending uint64) bool {
		if pending == 0 {
			return true
		}
		k := key{s, pending}
		if failed[k] {
			return false
		}
		for candidates := pending; candidates != 0; candidates &= candidates - 1 {
			i := bits.TrailingZeros64(candidates)
			if before[i]&pending != 0 {
				continue
			}
			next, out := step(s, history[i].Input)
			if out != history[i].Output {
				continue
			}
			order = append(order, i)
			if visit(next, pending&^(1<<i)) {
				return true
			}
			order = order[:len(order)-1]
		}
		failed[k] = true
		return false
	}
	if !visit(initial, uint64(1)<<len(history)-1) {
		return nil, Violation("history is not linearizable")
	}
	return order, nil
}
