package modeltest

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

var errEmpty = errors.New("empty")

type queue struct {
	mu    *sync.Mutex
	ready sync.Cond
	data  []int
}

func (q *queue) pop() (item int, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.data) == 0 {
		q.ready.Wait()
	}
	item = q.data[0]
	q.data = q.data[1:]
	if item == 0 {
		return 0, errEmpty
	}
	return
}

func transfer(s *schedtest.Scenario) {
	q := &queue{mu: new(sync.Mutex)}
	q.ready.L = q.mu
	data := make([]int, 3)
	part := data[1:2:2]
	x := &part[0]
	s.Go("put", func(a *schedtest.Actor) {
		n := a.Choose("value", 2)
		q.mu.Lock()
		defer q.mu.Unlock()
		*x = n
		if data[1] != n {
			panic("broken alias")
		}
		q.data = part
		q.ready.Signal()
	})
	s.Go("get", func(*schedtest.Actor) {
		value, err := q.pop()
		if (err == errEmpty) != (data[1] == 0) || value != data[1] {
			panic("bad pop")
		}
	})
}

func TestTransfer(t *testing.T) {
	m, err := schedtest.Compile(transfer)
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.Explore(schedtest.Options{})
	if err != nil {
		t.Fatal(err)
	}
	reduced, err := m.Explore(schedtest.Options{Reduction: schedtest.ReductionDynamicOrder})
	if err != nil || !reduced.Complete || reduced.Steps > a.Steps {
		t.Fatal(a, reduced, err)
	}
	b, err := m.Explore(schedtest.Options{Exhaustive: true})
	if err != nil || !a.Complete || a.States != b.States || a.Runs >= b.Runs {
		t.Fatal(a, b, err)
	}
}

func lost(s *schedtest.Scenario) {
	var n, done int
	s.Group("writer", 2, func(a *schedtest.Actor) {
		old := n
		a.Step("write")
		n = old + 1
		done++
	})
	s.Invariant(func() bool { return n == done })
}

func TestReplay(t *testing.T) {
	m, err := schedtest.Compile(lost)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || !strings.Contains(err.Error(), "invariant") {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(f.Reproducer())})
	if err == nil || !strings.Contains(err.Error(), "invariant") {
		t.Fatal(err)
	}
}

func clock(s *schedtest.Scenario) {
	s.Go("job", func(*schedtest.Actor) {
		start := time.Now()
		timer := time.AfterFunc(time.Second, func() {
			if time.Since(start) != 2*time.Second {
				panic("wrong time")
			}
		})
		if !timer.Stop() || timer.Stop() || timer.Reset(2*time.Second) {
			panic("bad timer status")
		}
	})
}

func TestClock(t *testing.T) {
	stats := schedtest.ModelConfig{}.Check(t, clock, schedtest.Options{})
	if stats.Steps != 3 {
		t.Fatal(stats)
	}
}

func unsupported(s *schedtest.Scenario) {
	s.Go("other", func(*schedtest.Actor) { go println("unsupported") })
}

func TestUnsupported(t *testing.T) {
	_, err := schedtest.Compile(unsupported)
	if err == nil || !strings.Contains(err.Error(), "unsupported instruction") || !strings.Contains(err.Error(), "model_test.go:") {
		t.Fatal(err)
	}
}

// A callback can still be sleeping when Reset starts a second invocation.
func overlap(s *schedtest.Scenario) {
	var count int
	timer := time.AfterFunc(time.Second, func() {
		count++
		time.Sleep(3 * time.Second)
		count--
	})
	s.Go("reset", func(*schedtest.Actor) {
		time.Sleep(2 * time.Second)
		if timer.Reset(time.Second) {
			panic("callback was already due")
		}
	})
	s.Invariant(func() bool { return count < 2 })
}

func TestOverlappingCallbacks(t *testing.T) {
	m, err := schedtest.Compile(overlap)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "invariant failed at model_test.go:154") {
		t.Fatal(err)
	}
}

func TestInline(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		var count int
		s.Go("mark", func(a *schedtest.Actor) { a.Step("write"); count++ })
		s.Invariant(func() bool { return count <= 1 })
	}, schedtest.Options{})
	outside := true
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("read", func(*schedtest.Actor) {
			if outside {
				panic("outside")
			}
		})
	})
	if err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatal(err)
	}
}

func TestSignalAndBroadcast(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		c := sync.NewCond(new(sync.Mutex))
		s.Go("signal", func(*schedtest.Actor) {
			c.Signal()
			c.Signal()
		})
		s.Go("wake", func(*schedtest.Actor) { c.Broadcast() })
	}, schedtest.Options{})
}

func TestStoredInterface(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var n any = 1
		s.Go("", func(*schedtest.Actor) {
			if n == nil || n.(int) != 1 {
				panic("lost type")
			}
		})
	}, schedtest.Options{})
}

func BenchmarkTransfer(b *testing.B) {
	m, err := schedtest.Compile(transfer)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := m.Explore(schedtest.Options{}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestZeroValue(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		type pair struct{ a, b int }
		data := make([]pair, 1)
		s.Go("clear", func(a *schedtest.Actor) {
			data[0] = pair{a: 1, b: 2}
			if data[0] == (pair{}) {
				panic("zero after store")
			}
			clear(data)
			a.Step("read")
			if data[0] != (pair{}) {
				panic("nonzero after clear")
			}
		})
	}, schedtest.Options{})
}

func TestLiveRegisters(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("actor", func(a *schedtest.Actor) {
			v := a.Choose("pick", 2)
			for i := range 2 {
				a.Step("keep")
				if v == 2 {
					panic("range")
				}
				v = (v + i) % 2
			}
			a.Step("forget")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	branch := func(n int) (schedtest.ModelState, schedtest.ModelState) {
		state := m.Resume(m.Initial, schedtest.Choice{Actor: 0})
		first := m.Resume(state, schedtest.Choice{Actor: 0, Variant: n})
		second := m.Resume(first, schedtest.Choice{Actor: 0})
		return first, m.Resume(second, schedtest.Choice{Actor: 0})
	}
	a, b := branch(0)
	c, d := branch(1)
	if a == c || b != d {
		t.Fatal(a, b, c, d)
	}
}

func TestAllocationOrder(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var slots [2][]int
		var ptr [2]*int
		s.Group("allocate", 2, func(a *schedtest.Actor) {
			i := a.Index()
			slots[i] = make([]int, 3)
			ptr[i] = &slots[i][1]
			*ptr[i] = i + 1
			defer func(p *int) {
				if p != ptr[i] || *p != i+1 {
					panic("stale defer")
				}
			}(ptr[i])
			a.Step("read")
			if slots[i][1] != i+1 {
				panic("broken alias")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	run := func(i int) schedtest.ModelState {
		s := m.Resume(m.Initial, schedtest.Choice{Actor: i})
		return m.Resume(s, schedtest.Choice{Actor: 1 - i})
	}
	if run(0) != run(1) {
		t.Fatal("allocation order changed the key")
	}
	if _, err := m.Explore(schedtest.Options{Exhaustive: true}); err != nil {
		t.Fatal(err)
	}
}

func TestDiscardedAllocations(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var head []int
		s.Go("replace", func(a *schedtest.Actor) {
			for {
				head = make([]int, 2)
				head[1] = 7
				a.Step("replace")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	stats, err := m.Explore(schedtest.Options{MaxSteps: 5})
	if err != nil || stats.States != 1 {
		t.Fatal(stats, err)
	}
}

func memoryProbe(s *schedtest.Scenario) {
	data := make([]int, 65536)
	s.Go("writer", func(a *schedtest.Actor) {
		for i := range 11 {
			data[i*4096] = a.Choose("bit", 2)
		}
	})
	s.Invariant(func() bool { return data[0] >= 0 })
}

// Measure retained memory separately from transient allocations. Warm
// the source cache before taking the first live heap measurement.
func BenchmarkRetained(b *testing.B) {
	if _, err := schedtest.Compile(memoryProbe); err != nil {
		b.Fatal(err)
	}
	var before, after runtime.MemStats
	var bytes, states uint64
	for b.Loop() {
		runtime.GC()
		runtime.ReadMemStats(&before)
		m, err := schedtest.Compile(memoryProbe)
		if err != nil {
			b.Fatal(err)
		}
		st, err := m.Explore(schedtest.Options{})
		if err != nil {
			b.Fatal(err)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		runtime.KeepAlive(m)
		if after.HeapAlloc > before.HeapAlloc {
			bytes += after.HeapAlloc - before.HeapAlloc
		}
		states += uint64(st.States)
	}
	b.ReportMetric(float64(bytes)/float64(states), "live-B/state")
}

func TestTimedReduction(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		ready := false
		time.AfterFunc(time.Second, func() { ready = true })
		s.Group("work", 2, func(a *schedtest.Actor) {
			a.Step("start")
			if ready {
				a.Step("after")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	st, err := m.Explore(schedtest.Options{Verify: true, Reduction: schedtest.ReductionDynamicOrder})
	if err != nil || !st.Complete {
		t.Fatal(st, err)
	}
}

func TestInferredReductions(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		var n int
		s.Group("writer", 3, func(*schedtest.Actor) {
			mu.Lock()
			defer mu.Unlock()
			n++
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Canonical == nil || m.Access == nil {
		t.Fatal("missing reductions")
	}
	if _, err := m.Explore(schedtest.Options{Verify: true}); err != nil {
		t.Fatal(err)
	}
	full, err := m.Explore(schedtest.Options{})
	if err != nil {
		t.Fatal(err)
	}
	reduced, err := m.Explore(schedtest.Options{Symmetry: true})
	if err != nil || reduced.States >= full.States {
		t.Fatal(full, reduced, err)
	}
	indexed, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var data [2]int
		s.Group("indexed", 2, func(a *schedtest.Actor) { data[a.Index()]++ })
	})
	if err != nil || indexed.Canonical != nil {
		t.Fatal("group uses actor identity", err)
	}
	a, b := indexed.Access(indexed.Initial, 0), indexed.Access(indexed.Initial, 1)
	if a.Unknown || b.Unknown || a.Write == 0 || b.Write == 0 || a.Write&b.Write != 0 {
		t.Fatal(a, b)
	}
	if _, err := indexed.Explore(schedtest.Options{Verify: true}); err != nil {
		t.Fatal(err)
	}
}

func TestBlockedDiagnostic(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		q := &queue{mu: new(sync.Mutex)}
		q.ready.L = q.mu
		var attempts int
		s.Go("consumer", func(a *schedtest.Actor) {
			retries := a.Choose("retry", 2)
			attempts++
			q.pop()
			if retries != 0 {
				panic("retry")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil {
		t.Fatal("missed deadlock")
	}
	for _, want := range []string{"Cond.Wait", "pop", "retries=0", "attempts=0→1", "model_test.go:"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %s in %v", want, err)
		}
	}
}

func TestUnknownModelMode(t *testing.T) {
	if _, err := (schedtest.ModelConfig{Mode: 255}).Compile(transfer); err == nil {
		t.Fatal("accepted unknown model mode")
	}
}

func TestReference(t *testing.T) {
	var baseline schedtest.Stats
	for _, cfg := range []schedtest.ModelConfig{{Mode: schedtest.ModelReference}, {Mode: schedtest.ModelCompare}} {
		m, err := cfg.Compile(transfer)
		if err != nil {
			t.Fatal(err)
		}
		st, err := m.Explore(schedtest.Options{})
		if err != nil || !st.Complete || st.States != st.Steps {
			t.Fatal(st, err)
		}
		if cfg.Mode == schedtest.ModelCompare && baseline != st {
			t.Fatal(baseline, st)
		}
		baseline = st
	}
	for _, setup := range []func(*schedtest.Scenario){handoff, timerExpiry, clock} {
		m, err := (schedtest.ModelConfig{Mode: schedtest.ModelCompare}).Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWaiterSets(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		c := sync.NewCond(&mu)
		var ready bool
		s.Go("", func(*schedtest.Actor) {
			mu.Lock()
			for !ready {
				c.Wait()
			}
			mu.Unlock()
		})
		s.Go("", func(*schedtest.Actor) { mu.Lock(); ready = true; c.Signal(); mu.Unlock() })
		s.Go("", func(*schedtest.Actor) { c.Broadcast() })
	})
	if err != nil {
		t.Fatal(err)
	}
	a := m.Access(m.Initial, 2)
	if a.Unknown || a.Probe || a.Write == 0 {
		t.Fatal(a)
	}
	if _, err := m.Explore(schedtest.Options{Verify: true, Reduction: schedtest.ReductionDPOR}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{Verify: true, Reduction: schedtest.ReductionPartialOrder}); err != nil {
		t.Fatal(err)
	}
}

func TestPartialAllocationOrder(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var slots [2]*int
		s.Group("store", 2, func(a *schedtest.Actor) {
			i := a.Index()
			slots[i] = new(int)
			a.Step("fill")
			*slots[i] = i + 1
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !m.Access(m.Initial, 0).Probe {
		t.Fatal("expected allocation")
	}
	full, err := m.Explore(schedtest.Options{})
	if err != nil {
		t.Fatal(err)
	}
	st, err := m.Explore(schedtest.Options{Verify: true, Reduction: schedtest.ReductionPartialOrder})
	if err != nil || st.Steps >= full.Steps {
		t.Fatal(full, st, err)
	}
}

func TestIndependentSlots(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 3)
		s.Group("write", 3, func(a *schedtest.Actor) {
			i := a.Index()
			slots[i] = 1
			a.Step("consume")
			if slots[i] != 1 {
				panic("slot overwritten")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	st := m.Search(t, schedtest.Options{Verify: true, Reduction: schedtest.ReductionDPOR})
	if st.Runs != 1 || st.Steps != 6 {
		t.Fatal(st)
	}
}

func TestStorageLimit(t *testing.T) {
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}, {Mode: schedtest.ModelReference}} {
		m, err := cfg.Compile(transfer)
		if err != nil {
			t.Fatal(err)
		}
		initial := m.StorageBytes()
		if initial == 0 {
			t.Fatal("unaccounted initial state")
		}
		stats, err := m.Explore(schedtest.Options{MaxBytes: initial})
		if err != schedtest.ErrStorageLimit || stats.Complete || m.StorageBytes() <= initial {
			t.Fatal(stats, err)
		}
		if _, err := m.Explore(schedtest.Options{MaxBytes: 1}); err != schedtest.ErrStorageLimit {
			t.Fatal(err)
		}
		if st, err := m.Explore(schedtest.Options{}); err != nil || !st.Complete {
			t.Fatal(st, err)
		}
	}
}

func sparseHeap(s *schedtest.Scenario) {
	type slot struct {
		data []int
		last *int
	}
	var slots [2]slot
	buf := make([]int, 65536)
	s.Go("", func(a *schedtest.Actor) {
		buf[60000] = 41
		for i := range 5 {
			j := i % 2
			data := make([]int, 2)
			data[1] = i
			slots[j] = slot{data, &data[1]}
			a.Step("replace")
			if *slots[j].last != i || buf[60000] != 41 {
				panic("stale reference")
			}
			if i > 0 && slots[1-j].data[1] != i-1 {
				panic("stale neighbor")
			}
		}
	})
}
func TestSparseHeap(t *testing.T) { schedtest.ModelConfig{}.Check(t, sparseHeap, schedtest.Options{}) }
func BenchmarkSparseHeap(b *testing.B) {
	if _, err := schedtest.Compile(sparseHeap); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		m, err := schedtest.Compile(sparseHeap)
		if err != nil {
			b.Fatal(err)
		}
		m.Search(b, schedtest.Options{})
	}
}

func TestTimedBacktracking(t *testing.T) {
	for _, setup := range []func(*schedtest.Scenario){timerExpiry, clock, func(s *schedtest.Scenario) {
		var fired int
		timer := time.AfterFunc(time.Second, func() { fired++ })
		s.Go("", func(*schedtest.Actor) { timer.Stop() })
		s.Go("", func(*schedtest.Actor) { timer.Reset(2 * time.Second) })
		s.Invariant(func() bool { return fired <= 2 })
	}} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range []schedtest.Options{{Verify: true, Reduction: schedtest.ReductionDPOR}, {Verify: true, Reduction: schedtest.ReductionPartialOrder}} {
			if st, err := m.Explore(o); err != nil || !st.Complete {
				t.Fatal(st, err)
			}
		}
	}
}

func TestAttemptDeadline(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		type status byte
		start := time.Now()
		s.Go("", func(*schedtest.Actor) {
			time.Sleep(time.Second)
			end := time.Now()
			if !start.Before(end) || end.Before(end) || !slices.Contains([]status{1, 2}, 2) || slices.Contains([]status(nil), 0) {
				panic("deadline")
			}
		})
	}, schedtest.Options{})
}

// The interpreted runner reports an invariant by its source position, as
// the native runner does, so native replay recognizes the same failure.
func TestReplayNativeInvariant(t *testing.T) {
	m, err := schedtest.Compile(stepLostUpdate)
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(schedtest.Options{})
	if failure == nil {
		t.Fatal("missed the lost update")
	}
	replay, err := m.ReplayNative(t, failure)
	if err != nil || !replay.Reproduced {
		t.Fatalf("native replay did not match: %v\nmodel: %v\nnative: %v", err, failure, replay.Native)
	}
}
