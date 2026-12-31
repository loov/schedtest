package native

import (
	"fmt"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

// TestStateFields checks that nested fields affect a snapshot unless
// explicitly omitted.
func TestStateFields(t *testing.T) {
	// reader pairs a tracked offset with a wakeup channel excluded from snapshots.
	type reader struct {
		offset uint64
		wake   chan int
	}
	// queue combines nested reader state with variable-length string data.
	type queue struct {
		readers []reader
		values  []string
	}
	q := queue{readers: []reader{{wake: make(chan int)}}, values: []string{"a\x00b", "c"}}
	r := Scheduler{State: func(s *State) { s.Add("q", &q, "readers[].wake") }}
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

// TestStateUnsupportedField checks that an unsupported value reports its full
// path through a slice.
func TestStateUnsupportedField(t *testing.T) {
	defer func() {
		if got := fmt.Sprint(recover()); !strings.Contains(got, "q[].wake (chan)") {
			t.Fatalf("want path to unsupported field, got %q", got)
		}
	}()
	r := Scheduler{State: func(s *State) { s.Add("q", []struct{ wake chan int }{{}}) }}
	r.hash()
}

// TestCapacityAffectsNextStep keeps equal-length slices distinct when their
// capacities affect the next step.
func TestCapacityAffectsNextStep(t *testing.T) {
	var consumed []int
	Search(t, func(r *Scheduler) {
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

// BenchmarkSnapshot measures snapshot encoding for a queue of readers with
// pending work.
func BenchmarkSnapshot(b *testing.B) {
	// reader mixes scalar, array and slice fields in one snapshot.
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
	r := Scheduler{State: func(s *State) { s.Add("queue", &q, "mu") }}
	b.ReportAllocs()
	for b.Loop() {
		q.readers[0].next++
		r.hash()
	}
}

// TestSnapshotPlanReuse checks that a cached encoding plan honors nested
// omissions and reads current values.
func TestSnapshotPlanReuse(t *testing.T) {
	// node exercises an omission inside a recursive slice of children.
	type node struct {
		x, y     int
		children []node
	}
	v := node{children: []node{{x: 1, y: 2}}}
	omit := "children[].x"
	r := Scheduler{State: func(s *State) { s.Add("n", &v, omit) }}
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

// TestGateKey checks that labels, variant counts and argument digests
// distinguish actor gates.
func TestGateKey(t *testing.T) {
	r := Scheduler{State: func(*State) {}}
	a := r.Go(func(*Actor) {})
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

// BenchmarkHashActors measures how gate label length affects the cost of
// hashing actors.
func BenchmarkHashActors(b *testing.B) {
	for _, n := range []int{8, 128} {
		label := strings.Repeat("x", n)
		b.Run(fmt.Sprintf("label=%d", n), func(b *testing.B) {
			r := Scheduler{State: func(*State) {}}
			for range 64 {
				r.Go(func(*Actor) {}).offer = offer{label: label, variants: 1}
			}
			b.ReportAllocs()
			for b.Loop() {
				r.hash()
			}
		})
	}
}

// TestStateRejectsBadAdd checks that Add panics on an omitted path that
// names no field and on a uintptr, which usually holds an address.
func TestStateRejectsBadAdd(t *testing.T) {
	type reader struct{ wake chan int }
	type queue struct{ readers []reader }
	for _, tc := range []struct {
		name string
		add  func(*State)
		want string
	}{
		{"typo", func(s *State) { s.Add("q", queue{}, "readers[].wkae") }, `omitted path "readers[].wkae"`},
		{"missing elem", func(s *State) { s.Add("q", queue{}, "readers.wake") }, `omitted path "readers.wake"`},
		{"extra dot", func(s *State) { s.Add("q", queue{}, "readers.[].wake") }, `omitted path "readers.[].wake"`},
		{"split indexes", func(s *State) { s.Add("q", [][]reader{}, "[].[].wake") }, `omitted path "[].[].wake"`},
		{"elements", func(s *State) { s.Add("q", queue{}, "readers[]") }, `omitted path "readers[]"`},
		{"uintptr", func(s *State) { s.Add("p", struct{ addr uintptr }{}) }, "p.addr (uintptr)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := searchPaths(t, func(r *Scheduler) {
				r.State = tc.add
				r.Go(func(a *Actor) { a.Step("step") })
			}, Options{})
			f, ok := search.Find[*Failure](err)
			if !ok || !strings.Contains(err.Error(), tc.want) || f.Matches(err) {
				t.Fatalf("want misuse containing %q, got %v", tc.want, err)
			}
		})
	}
	// Valid paths into nested slices and the value itself still work.
	r := Scheduler{State: func(s *State) {
		s.Add("q", queue{readers: []reader{{wake: nil}}}, "readers[].wake")
		s.Add("r", []reader{}, "[].wake")
		s.Add("nested", [1][]reader{{{}}}, "[][].wake")
	}}
	r.hash()
}
func TestMutexOwnerKey(t *testing.T) {
	r := Scheduler{State: func(*State) {}}
	mu := r.NewMutex("lock")
	a, b := r.Go(func(*Actor) {}), r.Go(func(*Actor) {})
	b.offer = offer{lock: mu, variants: 1}
	if mu.Snapshot().Ready() != 1 || !b.Ready() {
		t.Fatal("fresh lock blocks contender")
	}
	unlocked := r.hash()
	mu.owner = a
	first := r.hash()
	if mu.Snapshot().Ready() != 0 || b.Ready() || first == unlocked {
		t.Fatal("owner missing from lock state")
	}
	mu.owner = b
	if r.hash() == first {
		t.Fatal("merged different mutex owners")
	}
	mu.owner = a
	if r.hash() != first {
		t.Fatal("unstable owner key")
	}
}
func TestNativeWaitKey(t *testing.T) {
	r := Scheduler{State: func(*State) {}}
	a := r.Go(func(*Actor) {})
	a.offer = offer{label: "first", site: 1}
	start := r.hash()
	a.label = "second"
	if r.hash() == start {
		t.Error("merged helper calls with different labels")
	}
	outer := &nativeCall{label: "outer", site: 2}
	a.call.Store(&nativeCall{parent: outer, label: "inner", site: 3})
	start = r.hash()
	outer.site++
	if r.hash() == start {
		t.Error("merged pending callers in the same nested call")
	}
}
