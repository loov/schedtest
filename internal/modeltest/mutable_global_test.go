package modeltest

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/boundary"
	"github.com/loov/schedtest/internal/modeltest/testdata/fresh"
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

// Testify has a name that go test does not take for a test.
func Testify() { testified++ }

var testified int

// TestOrdinaryWriter checks that functions which only look like tests do
// not count as code that runs before a scenario.
func TestOrdinaryWriter(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			Testify()
			boundary.FuzzyMatch()
			boundary.TestMatch()
			if testified != 1 || boundary.Matches != 2 {
				a.Fatal("wrong start")
			}
		})
	}, schedtest.Options{})
}

var (
	addressedNumber = 7
	addressedMap    = make(map[int]int)
	addressedChan   = make(chan int, 2)
)

func readAddress[T any](p *T) T { return *p }

func mapSize(p *map[int]int) int      { return len(*p) }
func channelCapacity(p *chan int) int { return cap(*p) }

func TestGlobalAddressOrder(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"value first": func(s *schedtest.Scenario) {
			s.Go("check", func(*schedtest.Actor) {
				if addressedNumber != 7 || readAddress(&addressedNumber) != 7 {
					panic("wrong number")
				}
			})
		},
		"address first": func(s *schedtest.Scenario) {
			s.Go("check", func(*schedtest.Actor) {
				if readAddress(&addressedNumber) != 7 || addressedNumber != 7 {
					panic("wrong number")
				}
			})
		},
		"containers": func(s *schedtest.Scenario) {
			s.Go("check", func(*schedtest.Actor) {
				for range 2 {
					if cap(addressedChan) != 2 || channelCapacity(&addressedChan) != 2 || addressedMap == nil || mapSize(&addressedMap) != 0 {
						panic("wrong container")
					}
				}
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			schedtest.Check(t, setup, schedtest.Options{})
		})
	}
}

func TestFreshGlobals(t *testing.T) {
	fresh.Alias[0] = 100
	defer func() { fresh.Alias[0] = 3 }()
	m, err := (schedtest.ModelConfig{FreshGlobals: true, MaxHeapWords: 2 << 20, Mode: schedtest.ModelCompare}).Compile(fresh.Setup)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		m.Search(t, schedtest.Options{})
		if fresh.Values["a"][0] != 100 {
			t.Fatal("scenario wrote to host globals")
		}
	}
}
