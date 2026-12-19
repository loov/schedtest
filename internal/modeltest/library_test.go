package modeltest

import (
	"container/heap"
	"container/list"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"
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

// TestStringsBuilder checks the strings.Builder model, also through an
// interface.
func TestStringsBuilder(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			var b strings.Builder
			b.WriteString("ab")
			b.WriteByte('c')
			b.WriteRune('é')
			var w io.Writer = &b
			w.Write([]byte("d"))
			if b.String() != "abcéd" || b.Len() != 6 {
				panic(b.String())
			}
			b.Reset()
			if b.String() != "" {
				panic("reset")
			}
		})
	}, schedtest.Options{})
}

// panicText runs f and returns the string it panicked with.
func panicText(f func()) (text string) {
	defer func() { text, _ = recover().(string) }()
	f()
	return ""
}

// TestStringsBuilderCopy checks that writing to a copy of a used Builder
// panics as in Go, and that a copy of a zero Builder works.
func TestStringsBuilderCopy(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			var zero strings.Builder
			fresh := zero
			fresh.WriteString("ok")
			var b strings.Builder
			b.WriteString("a")
			a.Step("write")
			b.WriteString("b")
			c := b
			if text := panicText(func() { c.WriteString("c") }); text != "strings: illegal use of non-zero Builder copied by value" {
				panic(text)
			}
			c.Reset()
			c.WriteString("c")
			if b.String() != "ab" || c.String() != "c" || fresh.String() != "ok" {
				panic("contents")
			}
		})
	}, schedtest.Options{})
}

// TestMapsClone checks that maps.Clone copies entries and keeps nil.
func TestMapsClone(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		m := map[string]int{"a": 1}
		s.Go("", func(*schedtest.Actor) {
			c := maps.Clone(m)
			c["b"] = 2
			if len(m) != 1 || len(c) != 2 || c["a"] != 1 {
				panic("clone")
			}
			var empty map[string]int
			if maps.Clone(empty) != nil {
				panic("nil clone")
			}
		})
	}, schedtest.Options{})
}
