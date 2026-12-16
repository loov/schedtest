package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestStateFields(t *testing.T) {
	type reader struct {
		offset uint64
		wake   chan int
	}
	type queue struct {
		readers []reader
		values  []string
	}
	q := queue{readers: []reader{{wake: make(chan int)}}, values: []string{"a\x00b", "c"}}
	r := Run{State: func(s *State) { s.Add("q", &q, "readers[].wake") }}
	initial := r.hash()
	q.readers[0].wake = nil
	if r.hash() != initial {
		t.Fatal("omitted field changed the hash")
	}
	q.readers[0].offset++
	if r.hash() == initial {
		t.Fatal("missed unexported field")
	}
	q.readers[0].offset--
	q.values = []string{"a", "b\x00c"}
	if r.hash() == initial {
		t.Fatal("ambiguous string boundaries")
	}
	q.values = nil
	empty := r.hash()
	q.values = []string{}
	if r.hash() == empty {
		t.Fatal("nil and empty slices merged")
	}
}

func TestStateUnsupportedField(t *testing.T) {
	defer func() {
		if got := fmt.Sprint(recover()); !strings.Contains(got, "q[].wake (chan)") {
			t.Fatalf("want path to unsupported field, got %q", got)
		}
	}()
	r := Run{State: func(s *State) { s.Add("q", []struct{ wake chan int }{{}}) }}
	r.hash()
}

func TestCapacityAffectsNextStep(t *testing.T) {
	var consumed []int
	Search(t, func(r *Run) {
		var q []int
		r.Go(func(a *Actor) {
			n := a.Choose("reserve", 2)
			if n < 0 {
				return
			}
			q = make([]int, 0, n+1)
			if a.Step("consume") {
				consumed = append(consumed, cap(q))
			}
		})
		r.State = func(s *State) { s.Add("q", q) }
	}, Options{})
	if fmt.Sprint(consumed) != "[1 2]" {
		t.Fatal(consumed)
	}
}

func BenchmarkSnapshot(b *testing.B) {
	type reader struct {
		next    int
		flags   [3]bool
		pending []int
	}
	q := struct {
		mu      chan bool
		readers []reader
	}{readers: make([]reader, 8)}
	q.readers[0].flags[0] = true
	q.readers[0].pending = []int{1, 2}
	r := Run{State: func(s *State) { s.Add("queue", &q, "mu") }}
	b.ReportAllocs()
	for b.Loop() {
		q.readers[0].next++
		r.hash()
	}
}

func TestSnapshotPlanReuse(t *testing.T) {
	type node struct {
		x, y     int
		children []node
	}
	v := node{children: []node{{x: 1, y: 2}}}
	omit := "children[].x"
	r := Run{State: func(s *State) { s.Add("n", &v, omit) }}
	initial := r.hash()
	v.children[0].x++
	if initial != r.hash() {
		t.Fatal("omitted field changed snapshot")
	}
	omit = "children[].y"
	before := r.hash()
	v.children[0].x++
	if before == r.hash() {
		t.Fatal("stale omission list")
	}
	r.State = func(s *State) { s.Add("next", 1) }
	if r.hash() == before {
		t.Fatal("stale layout")
	}
}

func TestGateKey(t *testing.T) {
	r := Run{State: func(*State) {}}
	a := r.Go(nil)
	a.offer = offer{variants: 1, label: "read"}
	start := r.hash()
	for _, o := range []offer{{variants: 1, label: "write"}, {variants: 2, label: "read"}, {variants: 1, label: "read", digest: 3}} {
		a.offer = o
		if start == r.hash() {
			t.Fatal("merged", o)
		}
	}
	a.offer = offer{variants: 1, label: "read"}
	if start != r.hash() {
		t.Fatal("unstable gate key")
	}
}

func BenchmarkHashActors(b *testing.B) {
	for _, n := range []int{8, 128} {
		label := strings.Repeat("x", n)
		b.Run(fmt.Sprintf("label=%d", n), func(b *testing.B) {
			r := Run{State: func(*State) {}}
			for range 64 {
				r.Go(nil).offer = offer{label: label, variants: 1}
			}
			b.ReportAllocs()
			for b.Loop() {
				r.hash()
			}
		})
	}
}
