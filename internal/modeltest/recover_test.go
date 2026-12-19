package modeltest

import (
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// safely runs f and reports whether it panicked.
func safely(f func()) (failed bool) {
	defer func() {
		if r := recover(); r != nil {
			failed = true
		}
	}()
	f()
	return false
}

// TestRecover checks that a deferred recover stops a panic, that the
// function returns its named results and that other deferred calls run.
func TestRecover(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var mu sync.Mutex
		n := 0
		s.Go("", func(a *schedtest.Actor) {
			failed := safely(func() {
				mu.Lock()
				defer mu.Unlock()
				n++
				panic("boom")
			})
			if !failed || n != 1 {
				panic("recover missed the panic")
			}
			if safely(func() {}) {
				panic("recover without a panic")
			}
			a.Step("after")
			mu.Lock()
			mu.Unlock()
		})
	}, schedtest.Options{})
}

// TestRecoverValue checks that recover returns the panic value.
func TestRecoverValue(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			var got any
			func() {
				defer func() { got = recover() }()
				panic("boom")
			}()
			if got != "boom" {
				panic("wrong value")
			}
			if text, ok := got.(string); !ok || text != "boom" {
				panic("wrong string")
			}
		})
	}, schedtest.Options{})
}

// TestRecoverNested checks that recover only works directly in the
// deferred function and that an unrecovered panic reports its site.
func TestRecoverNested(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			defer func() {
				func() { _ = recover() }()
			}()
			panic("deep")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "TestRecoverNested$1$1: panic: deep") {
		t.Fatal(err)
	}
}

// TestRecoverRepanic checks that a panic from a deferred call replaces
// the first and a parked deferred call keeps the panic.
func TestRecoverRepanic(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var mu sync.Mutex
		s.Go("", func(a *schedtest.Actor) {
			var got any
			func() {
				defer func() { got = recover() }()
				defer mu.Lock()
				defer func() { panic("second") }()
				panic("first")
			}()
			if got != "second" {
				panic("wrong value")
			}
			mu.Unlock()
		})
		s.Go("", func(a *schedtest.Actor) {
			mu.Lock()
			a.Step("held")
			mu.Unlock()
		})
	}, schedtest.Options{})
}

// lockAfterPanic parks on mu while it unwinds a panic, then recovers.
func lockAfterPanic(mu *sync.Mutex) (failed bool) {
	defer func() { failed = recover() != nil }()
	defer mu.Lock()
	panic("x")
}

// TestRecoverAfterPark checks that a frame keeps the registers its
// Recover block reads while it parks between deferred calls.
func TestRecoverAfterPark(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var mu sync.Mutex
		s.Go("", func(*schedtest.Actor) {
			if !lockAfterPanic(&mu) {
				panic("missed recover")
			}
			mu.Unlock()
		})
		s.Go("", func(a *schedtest.Actor) {
			mu.Lock()
			a.Step("held")
			mu.Unlock()
		})
	}, schedtest.Options{})
}

// TestOnceFuncPanic checks that a panic in the callback of sync.OnceFunc
// and OnceValue repeats for every call without running it again.
func TestOnceFuncPanic(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		calls := 0
		f := sync.OnceFunc(func() { calls++; panic("once") })
		g := sync.OnceValue(func() int { calls++; panic("value") })
		s.Go("", func(*schedtest.Actor) {
			for range 2 {
				var got any
				func() {
					defer func() { got = recover() }()
					f()
				}()
				if got != "once" {
					panic("OnceFunc did not repeat the panic")
				}
				func() {
					defer func() { got = recover() }()
					g()
				}()
				if got != "value" {
					panic("OnceValue did not repeat the panic")
				}
			}
			if calls != 2 {
				panic("callback ran again")
			}
		})
	}, schedtest.Options{})
}

// TestGoexit checks that runtime.Goexit runs every deferred call, that
// recover returns nil while it runs and that the actor then ends.
func TestGoexit(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var wg sync.WaitGroup
		var mu sync.Mutex
		deferred := 0
		wg.Go(func() {
			defer func() { deferred++ }()
			func() {
				defer func() {
					if recover() != nil {
						panic("recovered Goexit")
					}
					deferred++
				}()
				mu.Lock()
				defer mu.Unlock()
				runtime.Goexit()
			}()
			panic("returned from Goexit")
		})
		s.Go("", func(*schedtest.Actor) {
			wg.Wait()
			mu.Lock()
			if deferred != 2 {
				panic("missed deferred call")
			}
			mu.Unlock()
		})
	}, schedtest.Options{})
}
