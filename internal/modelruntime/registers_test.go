package modelruntime

import (
	"slices"
	"testing"
)

func TestSuspendedOperand(t *testing.T) {
	l := Registers{slots: []int{1, 3, 7, 9, 10, 14}, base: []int64{5, 6, 7, 8, 9, 10}}
	for _, data := range [][]int64{l.base, {0, 20, 4, 0}, {11, 12, 13, 14, 15, 16}} {
		regs := l.Restore(data, 15)
		for _, i := range l.slots {
			if got := l.Read(data, i); got != regs[i] {
				t.Fatalf("register %d got %d want %d", i, got, regs[i])
			}
		}
	}
}

// A delta stores positions in the compacted register file, while suspended
// reads and restores use the original slots. Exercise both sides of a
// liveness mask boundary and the cutoff between sparse and dense changes.
func TestRegisterEncoding(t *testing.T) {
	const n = 130
	var scratch []int64
	for _, slots := range [][]int{nil, {63}, {0, 63, 64, 65, 129}, {1, 62, 63, 64, 65, 129}, {0, 1, 63, 64, 65, 128, 129}} {
		live := make([]uint64, 3)
		base := make([]int64, n)
		for _, i := range slots {
			live[i/64] |= 1 << (i % 64)
			base[i] = int64(i + 1)
		}
		layout := LiveRegisters(live, n)
		if !slices.Equal(layout.Slots(), slots) {
			t.Fatalf("got live slots %v, want %v", layout.Slots(), slots)
		}
		initial := slices.Clone(layout.Encode(slices.Clone(base), &scratch))
		if len(initial) > 0 {
			layout.SetBase(initial)
		}
		for mask := 0; mask < 1<<len(slots); mask++ {
			want := slices.Clone(base)
			for j, i := range slots {
				if mask&(1<<j) != 0 {
					want[i] = 0
				}
			}
			data := layout.Encode(slices.Clone(want), &scratch)
			if (len(data) == 0) != (mask == 0) {
				t.Fatalf("slots %v, mask %b: encoded %v", slots, mask, data)
			}
			if len(data) == 0 {
				data = initial
			}
			if got := layout.Restore(data, n); !slices.Equal(got, want) {
				t.Fatalf("slots %v, mask %b: restored %v, want %v", slots, mask, got, want)
			}
			for _, i := range slots {
				if got := layout.Read(data, i); got != want[i] {
					t.Fatalf("slots %v, mask %b: register %d got %d want %d", slots, mask, i, got, want[i])
				}
			}
		}
	}
}
