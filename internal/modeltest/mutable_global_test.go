package modeltest

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

var (
	visitsMu sync.Mutex
	visits   int
	start    = 10
	seen     = map[string]int{}
	racy     int
	preset   int
)

func hit() {
	visitsMu.Lock()
	defer visitsMu.Unlock()
	visits++
	start++
	seen["hit"]++
}

func setPreset() { preset = 1 }

// TestMutableGlobal checks that globals written under a package-level
// mutex start from their initial values in every run.
func TestMutableGlobal(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var wg sync.WaitGroup
		wg.Add(2)
		for range 2 {
			s.Go("", func(*schedtest.Actor) { defer wg.Done(); hit() })
		}
		s.Go("check", func(*schedtest.Actor) {
			wg.Wait()
			if visits != 2 || start != 12 || seen["hit"] != 2 {
				panic("lost update")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	stats, err := m.Explore(schedtest.Options{})
	if err != nil || !stats.Complete {
		t.Fatal(stats, err)
	}
}

// TestMutableGlobalRace checks that the search finds a lost update to a
// global.
func TestMutableGlobalRace(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		for range 2 {
			s.Go("", func(a *schedtest.Actor) {
				n := racy
				a.Step("read")
				racy = n + 1
			})
		}
		s.Invariant(func() bool { return racy <= 2 })
		s.Eventually(func() bool { return racy == 2 })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || errors.As(err, new(schedtest.Limitation)) {
		t.Fatalf("missed lost update: %v", err)
	}
}

// TestTestWritesGlobalThroughHelper checks that the model rejects a
// global that a test writes through a helper before it runs a scenario.
func TestTestWritesGlobalThroughHelper(t *testing.T) {
	setPreset()
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) { setPreset() })
	})
	if err == nil || !strings.Contains(err.Error(), "modeltest.preset") {
		t.Fatal(err)
	}
}
