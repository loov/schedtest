package modeltest

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func releaseReader(mu *sync.RWMutex) { defer mu.RUnlock() }

func TestForeignReadOwners(t *testing.T) {
	for i := range 4 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			var mu sync.RWMutex
			ready := make(chan bool, 2)
			done := make(chan bool)
			for k := range 2 {
				s.Go("reader", func(*schedtest.Actor) {
					mu.RLock()
					ready <- true
					<-done
					if k == i%2 {
						needsReadLock(&mu)
					}
				})
			}
			s.Go("release", func(*schedtest.Actor) {
				<-ready
				<-ready
				if i < 2 {
					mu.RUnlock()
				} else {
					releaseReader(&mu)
				}
				close(done)
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		checkReductions(t, m, "needsReadLock requires")
	}
}

func TestForeignReadSetup(t *testing.T) {
	for _, held := range []bool{false, true} {
		m, err := schedtest.CompileCase(held, func(s *schedtest.Scenario, held bool) {
			var mu sync.RWMutex
			mu.RLock()
			ready := make(chan bool, 1)
			done := make(chan bool)
			s.Go("reader", func(*schedtest.Actor) {
				mu.RLock()
				ready <- true
				<-done
				if held {
					needsReadLock(&mu)
				} else {
					needsNoReadLock(&mu)
				}
			})
			s.Go("release", func(*schedtest.Actor) {
				<-ready
				mu.RUnlock()
				close(done)
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		checkReductions(t, m, "requires")
	}
}

func TestOwnReadRelease(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var mu sync.RWMutex
		mu.RLock()
		s.Go("reader", func(*schedtest.Actor) {
			mu.RLock()
			mu.RLock()
			releaseReader(&mu)
			needsReadLock(&mu)
			mu.RUnlock()
			needsNoReadLock(&mu)
			needsReader(&mu)
			mu.RUnlock()
		})
	}, schedtest.Options{})
}
