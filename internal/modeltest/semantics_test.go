package modeltest

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

// outcomes collects the out/ step labels of every complete interpreted path
// and, if native, checks that native Go reaches no outcome the model misses.
// Native runs switch goroutines only at steps, so they can reach fewer
// outcomes. A native goroutine must not step while it holds a sync lock,
// because synctest cannot tell when the others are blocked on it.
func outcomes(t *testing.T, setup func(*schedtest.Scenario), runNative bool) map[string]bool {
	t.Helper()
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	var seen map[string]bool
	opts := schedtest.Options{Exhaustive: true, Trace: func(path []schedtest.Choice) {
		var trace string
		for _, c := range path {
			if label, ok := strings.CutPrefix(c.Label, "out/"); ok {
				trace += label + " "
			}
		}
		seen[trace] = true
	}}
	seen = map[string]bool{}
	if runNative {
		if _, err := native.Explore(t, setup, opts); err != nil {
			t.Fatal(err)
		}
	}
	reached := seen
	seen = map[string]bool{}
	if _, err := m.Explore(opts); err != nil {
		t.Fatal(err)
	}
	for trace := range reached {
		if !seen[trace] {
			t.Errorf("native outcome %q missing from %v", trace, seen)
		}
	}
	return seen
}

// fusedSend publishes a flag in the same step that reaches an unbuffered
// send. Go can preempt the sender between the two, so a select that sees
// the flag can still find no waiting sender.
func fusedSend(s *schedtest.Scenario) {
	var ready atomic.Bool
	ch := make(chan int)
	s.Go("sender", func(a *schedtest.Actor) {
		ready.Store(true)
		ch <- 1
	})
	s.Go("poller", func(a *schedtest.Actor) {
		if !ready.Load() {
			<-ch
			return
		}
		select {
		case <-ch:
			a.Step("out/received")
		default:
			a.Step("out/default")
			<-ch
		}
	})
}

// fusedWriter publishes a flag in the same step that reaches RWMutex.Lock.
// Go can preempt the writer between the two, so a reader that sees the flag
// can still take the read lock before the writer.
func fusedWriter(s *schedtest.Scenario) {
	var mu sync.RWMutex
	var flag atomic.Bool
	var x int
	s.Go("writer", func(a *schedtest.Actor) {
		flag.Store(true)
		mu.Lock()
		x = 1
		mu.Unlock()
	})
	s.Go("reader", func(a *schedtest.Actor) {
		if !flag.Load() {
			return
		}
		mu.RLock()
		if x == 0 {
			a.Step("out/read0")
		} else {
			a.Step("out/read1")
		}
		mu.RUnlock()
	})
}

// queuedWriters parks a reader and a second writer behind the first writer.
// The second writer cannot announce itself until the first unlocks.
// A reader that has done nothing visible can still run on either side.
func queuedWriters(s *schedtest.Scenario) {
	var mu sync.RWMutex
	var x int
	s.Go("first", func(a *schedtest.Actor) {
		mu.Lock()
		x = 1
		a.Step("first")
		mu.Unlock()
	})
	s.Go("second", func(a *schedtest.Actor) {
		mu.Lock()
		x = 2
		mu.Unlock()
	})
	s.Go("reader", func(a *schedtest.Actor) {
		mu.RLock()
		switch x {
		case 0:
			a.Step("out/read0")
		case 1:
			a.Step("out/read1")
		default:
			a.Step("out/read2")
		}
		mu.RUnlock()
	})
}

// tryBehindWriter tries a read lock while a reader holds the lock and a
// writer may be queued behind it. Go's TryRLock fails once the writer has
// announced itself, so the attempt can fail before the reader releases.
// TryLock fails while anyone holds or awaits the lock. The reader steps
// while it holds the lock, so only the model runs it.
func tryBehindWriter(s *schedtest.Scenario) {
	var mu sync.RWMutex
	mu.RLock()
	s.Go("reader", func(a *schedtest.Actor) {
		a.Step("out/released")
		mu.RUnlock()
	})
	s.Go("writer", func(*schedtest.Actor) {
		mu.Lock()
		mu.Unlock()
	})
	s.Go("try", func(a *schedtest.Actor) {
		if mu.TryRLock() {
			mu.RUnlock()
			a.Step("out/read")
		} else {
			a.Step("out/noread")
		}
		if mu.TryLock() {
			mu.Unlock()
			a.Step("out/write")
		}
	})
}

// observe polls after it sees flag. The fused scenarios below set the flag
// in the same step that reaches the operation that poll looks for. Go can
// preempt the actor between the two, so poll can miss the operation.
func observe(s *schedtest.Scenario, flag *atomic.Bool, poll func() bool) {
	s.Go("poll", func(a *schedtest.Actor) {
		if !flag.Load() {
			return
		}
		if poll() {
			a.Step("out/after")
		} else {
			a.Step("out/before")
		}
	})
}

func fusedClose(s *schedtest.Scenario) {
	var flag atomic.Bool
	ch := make(chan int)
	s.Go("closer", func(*schedtest.Actor) {
		flag.Store(true)
		close(ch)
	})
	observe(s, &flag, func() bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	})
}

// fusedDeferredClose reaches the close after an unlock, both deferred.
func fusedDeferredClose(s *schedtest.Scenario) {
	var mu sync.Mutex
	set := false
	ch := make(chan int)
	s.Go("closer", func(*schedtest.Actor) {
		defer close(ch)
		mu.Lock()
		defer mu.Unlock()
		set = true
	})
	s.Go("poll", func(a *schedtest.Actor) {
		mu.Lock()
		seen := set
		mu.Unlock()
		if !seen {
			return
		}
		select {
		case <-ch:
			a.Step("out/after")
		default:
			a.Step("out/before")
		}
	})
}

func fusedCancel(s *schedtest.Scenario) {
	var flag atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	s.Go("cancel", func(*schedtest.Actor) {
		flag.Store(true)
		cancel()
	})
	observe(s, &flag, func() bool { return ctx.Err() != nil })
}

func fusedDeferredCancel(s *schedtest.Scenario) {
	var flag atomic.Bool
	ctx, cancel := context.WithCancelCause(context.Background())
	s.Go("cancel", func(*schedtest.Actor) {
		defer cancel(nil)
		flag.Store(true)
	})
	observe(s, &flag, func() bool { return ctx.Err() != nil })
}

func fusedUnlock(s *schedtest.Scenario) {
	var flag atomic.Bool
	var mu sync.Mutex
	s.Go("holder", func(*schedtest.Actor) {
		mu.Lock()
		flag.Store(true)
		mu.Unlock()
	})
	observe(s, &flag, mu.TryLock)
}

func fusedDeferredUnlock(s *schedtest.Scenario) {
	var flag atomic.Bool
	var mu sync.Mutex
	s.Go("holder", func(*schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		flag.Store(true)
	})
	observe(s, &flag, mu.TryLock)
}

func fusedWriteUnlock(s *schedtest.Scenario) {
	var flag atomic.Bool
	var mu sync.RWMutex
	s.Go("holder", func(*schedtest.Actor) {
		mu.Lock()
		flag.Store(true)
		mu.Unlock()
	})
	observe(s, &flag, mu.TryRLock)
}

func fusedReadUnlock(s *schedtest.Scenario) {
	var flag atomic.Bool
	var mu sync.RWMutex
	s.Go("holder", func(*schedtest.Actor) {
		mu.RLock()
		defer mu.RUnlock()
		flag.Store(true)
	})
	observe(s, &flag, mu.TryLock)
}

// stoppedTicker stops a ticker that has a tick waiting in its channel. Since
// Go 1.23, Stop discards the tick. Native runs cannot sleep inside an actor,
// so only the model runs it.
func stoppedTicker(s *schedtest.Scenario) {
	s.Go("", func(a *schedtest.Actor) {
		tick := time.NewTicker(time.Second)
		time.Sleep(2 * time.Second)
		tick.Stop()
		select {
		case <-tick.C:
			a.Step("out/stale")
		default:
			a.Step("out/empty")
		}
	})
}

// TestSemantics compares the interpreted outcomes of small scenarios with
// the outcomes Go allows. Each case documents why Go reaches its outcomes.
func TestSemantics(t *testing.T) {
	fused := []string{"", "before ", "after "}
	for name, tc := range map[string]struct {
		setup  func(*schedtest.Scenario)
		native bool
		want   []string
	}{
		"fused send":            {fusedSend, true, []string{"", "received ", "default "}},
		"fused writer":          {fusedWriter, true, []string{"", "read0 ", "read1 "}},
		"fused close":           {fusedClose, true, fused},
		"fused deferred close":  {fusedDeferredClose, false, fused},
		"fused cancel":          {fusedCancel, true, fused},
		"fused deferred cancel": {fusedDeferredCancel, true, fused},
		"fused unlock":          {fusedUnlock, true, fused},
		"fused deferred unlock": {fusedDeferredUnlock, true, fused},
		"fused write unlock":    {fusedWriteUnlock, true, fused},
		"fused read unlock":     {fusedReadUnlock, true, fused},
		"stopped ticker":        {stoppedTicker, false, []string{"empty "}},
		"queued writers":        {queuedWriters, false, []string{"read0 ", "read1 ", "read2 "}},
		"try behind writer": {tryBehindWriter, false, []string{
			"read released ", "noread released ", "released read ", "released noread ", "noread released write ",
			"read released write ", "released read write ", "released noread write ",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			got := outcomes(t, tc.setup, tc.native)
			for _, w := range tc.want {
				if !got[w] {
					t.Errorf("missing %q in %v", w, got)
				}
			}
			if len(got) != len(tc.want) {
				t.Errorf("got %v, want %q", got, tc.want)
			}
		})
	}
}

// The writer mutex excludes TryLock before Lock or TryLock announces
// the writer to readers and after Unlock admits readers again.
func TestWriterMutexWindows(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"Lock": func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			var entered atomic.Bool
			s.Go("write", func(*schedtest.Actor) { mu.Lock(); entered.Store(true); mu.Unlock() })
			observeWriter(s, &mu, &entered)
		},
		"TryLock": func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			var entered atomic.Bool
			s.Go("write", func(*schedtest.Actor) {
				if mu.TryLock() {
					entered.Store(true)
					mu.Unlock()
				}
			})
			observeWriter(s, &mu, &entered)
		},
		"Unlock": func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			mu.Lock()
			s.Go("release", func(*schedtest.Actor) { defer mu.Unlock() })
			s.Go("try", func(a *schedtest.Actor) {
				if mu.TryRLock() {
					mu.RUnlock()
					if !mu.TryLock() {
						a.Step("out/window")
					} else {
						mu.Unlock()
					}
				}
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := outcomes(t, setup, true)
			if !got["window "] || !got[""] {
				t.Fatal(got)
			}
			schedtest.Check(t, setup, schedtest.Options{Verify: true})
		})
	}
}

func observeWriter(s *schedtest.Scenario, mu *sync.RWMutex, entered *atomic.Bool) {
	s.Go("observe", func(a *schedtest.Actor) {
		if mu.TryLock() {
			mu.Unlock()
			return
		}
		if mu.TryRLock() {
			before := !entered.Load()
			mu.RUnlock()
			if before {
				a.Step("out/window")
			}
		}
	})
}
