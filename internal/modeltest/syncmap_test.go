package modeltest

import (
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type mapKey struct{ a, b int }

// TestSyncMapMethods runs each sync.Map method once and checks its results.
func TestSyncMapMethods(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var m sync.Map
		m.Store(mapKey{1, 2}, "a")
		s.Go("ops", func(a *schedtest.Actor) {
			if v, ok := m.Load(mapKey{1, 2}); !ok || v != "a" {
				a.Fatal("Load")
			}
			if _, ok := m.Load(mapKey{2, 1}); ok {
				a.Fatal("Load missing")
			}
			if v, loaded := m.LoadOrStore("k", 1); loaded || v != 1 {
				a.Fatal("LoadOrStore new")
			}
			if v, loaded := m.LoadOrStore("k", 2); !loaded || v != 1 {
				a.Fatal("LoadOrStore existing")
			}
			if v, loaded := m.Swap("k", 3); !loaded || v != 1 {
				a.Fatal("Swap")
			}
			if m.CompareAndSwap("k", 1, 4) || !m.CompareAndSwap("k", 3, 4) {
				a.Fatal("CompareAndSwap")
			}
			if m.CompareAndDelete("k", 3) || !m.CompareAndDelete("k", 4) {
				a.Fatal("CompareAndDelete")
			}
			if v, loaded := m.LoadAndDelete(mapKey{1, 2}); !loaded || v != "a" {
				a.Fatal("LoadAndDelete")
			}
			if v, loaded := m.Swap(1, true); loaded || v != nil {
				a.Fatal("Swap missing")
			}
			if v, ok := m.Load(1); !ok || v != true {
				a.Fatal("Swap did not insert")
			}
			m.Store(2, true)
			m.Delete(1)
			n := 0
			m.Range(func(k, v any) bool {
				n++
				return true
			})
			if n != 1 {
				a.Fatalf("Range visited %d", n)
			}
			m.Clear()
			if _, ok := m.Load(2); ok {
				a.Fatal("Clear")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

// TestSyncMapRace checks that two LoadOrStore calls agree on one value,
// while a Load followed by a Store can lose an update.
func TestSyncMapRace(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var m sync.Map
		winners := 0
		s.Group("store", 2, func(a *schedtest.Actor) {
			v, loaded := m.LoadOrStore("k", a.Index())
			if !loaded {
				winners++
			}
			if w, _ := m.Load("k"); w != v {
				a.Fatal("LoadOrStore disagrees")
			}
		})
		s.Invariant(func() bool {
			_, ok := m.Load("k")
			return winners <= 1 && ok == (winners == 1)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})

	m, err = schedtest.Compile(func(s *schedtest.Scenario) {
		var m sync.Map
		m.Store("n", 0)
		var wg sync.WaitGroup
		wg.Add(2)
		s.Group("add", 2, func(*schedtest.Actor) {
			v, _ := m.Load("n")
			m.Store("n", v.(int)+1)
			wg.Done()
		})
		s.Go("check", func(a *schedtest.Actor) {
			wg.Wait()
			if v, _ := m.Load("n"); v != 2 {
				a.Fatal("lost update")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "lost update") {
		t.Fatal(err)
	}
}

// TestSyncMapRange checks that Range reads each key at its own time. The
// writer updates key 1 and then key 2, while Range visits them in that
// order. Only a Range that reads keys one by one, as Go's does, can see the
// old key 1 with the new key 2.
func TestSyncMapRange(t *testing.T) {
	got := outcomes(t, func(s *schedtest.Scenario) {
		var m sync.Map
		m.Store(1, 0)
		m.Store(2, 0)
		s.Go("writer", func(*schedtest.Actor) {
			m.Store(1, 1)
			m.Store(2, 1)
		})
		s.Go("range", func(a *schedtest.Actor) {
			seen := ""
			m.Range(func(k, v any) bool {
				seen += strconv.Itoa(v.(int))
				return true
			})
			a.Step("out/" + seen)
		})
	}, true)
	for _, want := range []string{"00 ", "01 ", "10 ", "11 "} {
		if !got[want] {
			t.Errorf("missing %q in %v", want, got)
		}
	}
	if len(got) != 4 {
		t.Fatal(got)
	}
}
