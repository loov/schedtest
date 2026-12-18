package modeltest

import (
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// TestSynchronization checks that initialization runs once and readers observe
// the writers' synchronized updates.
func TestSynchronization(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var wg sync.WaitGroup
		var mu sync.RWMutex
		var once sync.Once
		var calls, writes int
		wg.Add(2)
		for range 2 {
			s.Go("", func(a *schedtest.Actor) {
				defer wg.Done()
				once.Do(func() { a.Step("init"); calls++ })
				if calls != 1 {
					panic("once returned early")
				}
				mu.Lock()
				defer mu.Unlock()
				n := writes
				a.Step("write")
				writes = n + 1
			})
		}
		s.Go("", func(a *schedtest.Actor) {
			mu.RLock()
			n := writes
			a.Step("read")
			if writes != n {
				panic("concurrent write")
			}
			mu.RUnlock()
			wg.Wait()
			if writes != 2 {
				panic("wait returned early")
			}
		})
	}
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

// TestMisuse checks that the model fails like Go for misuse of channels and
// sync types, and that a receive from a closed channel succeeds.
func TestMisuse(t *testing.T) {
	for want, setup := range map[string]func(*schedtest.Scenario){
		"close of nil channel": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var ch chan int
				close(ch)
			})
		},
		"close of closed channel": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				ch := make(chan int)
				close(ch)
				close(ch)
			})
		},
		"send on closed channel": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				ch := make(chan int, 1)
				close(ch)
				ch <- 1
			})
		},
		"unlock of unlocked RWMutex": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var mu sync.RWMutex
				mu.Unlock()
			})
		},
		"RUnlock of unlocked RWMutex": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var mu sync.RWMutex
				mu.RUnlock()
			})
		},
		"negative WaitGroup counter": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var wg sync.WaitGroup
				wg.Done()
			})
		},
		"deadlock": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var once sync.Once
				once.Do(func() { once.Do(func() {}) })
			})
		},
		"": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				ch := make(chan int)
				close(ch)
				if x, ok := <-ch; x != 0 || ok {
					panic("closed receive")
				}
			})
		},
	} {
		t.Run(want, func(t *testing.T) {
			m, err := schedtest.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{})
			if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
				t.Fatalf("want %q, got %v", want, err)
			}
		})
	}
}
