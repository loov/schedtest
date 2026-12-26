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
			if got := l.word(); got != tc.word {
				t.Errorf("limit %d: selected %s, want %s", tc.n, got, tc.word)
			}
		}
	}
}
