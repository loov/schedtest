package schedtest

import (
	"strings"
	"testing"
)

func TestDeepJoinText(t *testing.T) {
	// Keep the leaf and the whole left spine in a flat model heap.
	const depth = 2048
	heap := []int64{0, 1, 0}
	leaf := errorTag - 1
	root := leaf
	for range depth {
		next := errorTag - int64(len(heap))
		heap = append(heap, 0, -2, root, leaf)
		root = next
	}
	v := Executor{image: &image{program: &program{text: []string{"", "x"}}, flat: heap, size: int64(len(heap))}}
	want := strings.Repeat("x\n", depth) + "x"
	allocs := testing.AllocsPerRun(3, func() {
		if v.errorText(root) != want {
			t.Fatal("wrong message")
		}
	})
	if allocs > depth/2 {
		t.Fatalf("%.0f allocations for %d joins", allocs, depth)
	}
}
