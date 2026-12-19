package modeltest

import (
	"container/heap"
	"container/list"
	"maps"
	"slices"
	"sort"
	"testing"

	"github.com/loov/schedtest"
)

// intHeap is a min-heap for container/heap.
type intHeap []int

func (h intHeap) Len() int           { return len(h) }
func (h intHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h intHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *intHeap) Push(x any)        { *h = append(*h, x.(int)) }

func (h *intHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// TestSourceLibrary checks that the model runs standard packages written
// in plain Go from source.
func TestSourceLibrary(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		m := map[int]string{2: "b", 1: "a"}
		s.Go("", func(*schedtest.Actor) {
			x := []int{3, 1, 2}
			slices.Sort(x)
			if !slices.Equal(x, []int{1, 2, 3}) || slices.Index(x, 2) != 1 {
				panic("slices")
			}
			sort.Sort(sort.Reverse(sort.IntSlice(x)))
			if x[0] != 3 || sort.SearchInts([]int{1, 3}, 3) != 1 {
				panic("sort")
			}
			if keys := slices.Sorted(maps.Keys(m)); !slices.Equal(keys, []int{1, 2}) {
				panic("maps")
			}
			h := &intHeap{3, 1}
			heap.Init(h)
			heap.Push(h, 0)
			if heap.Pop(h).(int) != 0 || heap.Pop(h).(int) != 1 {
				panic("heap")
			}
			l := list.New()
			l.PushBack(1)
			l.PushFront(0)
			if l.Len() != 2 || l.Front().Value.(int) != 0 {
				panic("list")
			}
		})
	}, schedtest.Options{})
}
