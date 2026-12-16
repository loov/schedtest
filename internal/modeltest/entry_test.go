package modeltest

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

func TestEntry(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		var n int
		s.Group("inc", 2, func(a *schedtest.Actor) {
			mu.Lock()
			n++
			mu.Unlock()
		})
		s.Go("check", func(a *schedtest.Actor) {
			want := a.Choose("count", 3)
			mu.Lock()
			if want == n {
				n = 0
			}
			mu.Unlock()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	full := m.Search(t, schedtest.Options{})
	opts := schedtest.Options{Verify: true, Reduction: schedtest.ReductionEntry}
	reduced := m.Search(t, opts)
	if !reduced.Complete || reduced.States >= full.States || reduced.Steps >= full.Steps {
		t.Fatal(full, reduced)
	}
	opts.Verify = false
	if got := m.Search(t, opts); got != reduced {
		t.Fatal(got, reduced)
	}
	// A user check might distinguish which actor arrived at the lock first.
	check := m.Check
	m.Check = func(s schedtest.ModelState) error { return check(s) }
	if got := m.Search(t, opts); got != full {
		t.Fatal(got, full)
	}
}

func TestEntryConflict(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		var changed bool
		s.Go("reader", func(a *schedtest.Actor) {
			before := changed
			mu.Lock()
			if before {
				a.Fatal("writer ran first")
			}
			mu.Unlock()
		})
		s.Go("writer", func(a *schedtest.Actor) { changed = true })
	})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	_, err = m.Explore(schedtest.Options{
		Reduction: schedtest.ReductionEntry,
		Storage:   func(schedtest.StorageStats) { calls++ },
	})
	if calls != 1 || err == nil || !strings.Contains(err.Error(), "writer ran first") {
		t.Fatal(calls, err)
	}
	f := err.(*schedtest.Failure)
	if len(f.Path) == 0 || f.Path[0].Actor != 1 {
		t.Fatal(f.Path)
	}
}

func TestEntryClock(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		start := time.Now()
		var mu sync.Mutex
		s.Go("reader", func(a *schedtest.Actor) {
			elapsed := time.Since(start)
			mu.Lock()
			if elapsed > 0 {
				a.Fatal("clock advanced before entry")
			}
			mu.Unlock()
		})
		s.Go("timer", func(a *schedtest.Actor) { time.Sleep(time.Second) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{Reduction: schedtest.ReductionEntry, Verify: true})
	if err == nil || !strings.Contains(err.Error(), "clock advanced before entry") {
		t.Fatal(err)
	}
}
