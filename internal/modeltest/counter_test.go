//go:build go1.28

package modeltest

import (
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type hits uint64

// TestCounter checks that concurrent adds to a sync.Counter lose no update.
func TestCounter(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var c sync.Counter[hits]
		var wg sync.WaitGroup
		wg.Add(2)
		s.Group("add", 2, func(*schedtest.Actor) {
			c.Add(1)
			c.Add(2)
			wg.Done()
		})
		s.Go("sum", func(a *schedtest.Actor) {
			wg.Wait()
			if c.Value() != 6 {
				a.Fatal("lost update")
			}
		})
		s.Invariant(func() bool { return c.Value() <= 6 })
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

// TestFloatCounter checks that a float counter fails at load, since the
// model only handles counters whose addition is associative.
func TestFloatCounter(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var c sync.Counter[float64]
		s.Go("add", func(*schedtest.Actor) { c.Add(1) })
	})
	if err == nil || !strings.Contains(err.Error(), "sync.Counter[float64]") {
		t.Fatal(err)
	}
}

// TestNarrowCounter checks that a counter over a narrower integer fails at
// load, since the model would not wrap it.
func TestNarrowCounter(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var c sync.Counter[uint8]
		s.Go("add", func(*schedtest.Actor) { c.Add(1) })
	})
	if err == nil || !strings.Contains(err.Error(), "sync.Counter[uint8]") {
		t.Fatal(err)
	}
}
