package ssac

import (
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestSliceWord(t *testing.T) {
	for _, tc := range []struct {
		n    int
		word string
	}{{255, "uint8"}, {256, "uint16"}, {65535, "uint16"}, {65536, "int"}} {
		for _, l := range []layout{{shared: tc.n}, {refs: map[ssa.Value]origins{nil: {bound: tc.n}}}} {
			if got := word(l.limit()); got != tc.word {
				t.Errorf("limit %d: selected %s, want %s", tc.n, got, tc.word)
			}
		}
	}
}

func TestGrowthBound(t *testing.T) {
	for capacity := 0; capacity <= 32; capacity++ {
		for length := 0; length <= 64; length++ {
			largest := 0
			for c := 0; c <= capacity; c++ {
				for n := c + 1; n <= length; n++ {
					largest = max(largest, n, 2*c)
				}
			}
			if got := growthBound(capacity, length); got != largest {
				t.Fatalf("capacity %d length %d: reserved %d, want %d", capacity, length, got, largest)
			}
		}
	}
}
