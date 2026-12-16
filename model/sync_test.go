package model_test

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/model"
)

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
	m, err := model.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}
