package modeltest

import (
	"context"
	"errors"
	"math/bits"
	"runtime"
	"runtime/trace"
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

type attempt interface{ do(f func()) string }

// guard recovers in a method that scenarios reach only through attempt.
type guard struct{}

func (guard) do(f func()) (text string) {
	defer func() {
		if err, ok := recover().(error); ok {
			text = err.Error()
		}
	}()
	f()
	return ""
}

// coded is an error that the scenario only passes to panic.
type coded struct{ code string }

func (c coded) Error() string { return c.code }

// TestRecoverInInterfaceMethod checks a recover that analysis finds only
// when it resolves interface methods, for a runtime error and for a
// value that only a panic uses.
func TestRecoverInInterfaceMethod(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			var try attempt = guard{}
			var p *int
			if text := try.do(func() { *p = 1 }); text != "runtime error: invalid memory address or nil pointer dereference" {
				a.Fatal(text)
			}
			if text := try.do(func() { panic(coded{"boom"}) }); text != "boom" {
				a.Fatal(text)
			}
		})
	})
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

// runtimeFailure runs f and returns the text of the runtime error it
// panicked with, or "" when it did not panic with one.
func runtimeFailure(f func()) (text string) {
	defer func() {
		if e, ok := recover().(runtime.Error); ok {
			text = e.Error()
		}
	}()
	f()
	return ""
}

type point struct{ x int }

// TestRecoverRuntimeError checks that a deferred function recovers the
// runtime errors of the interpreter with Go's text.
func TestRecoverRuntimeError(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			xs := []int{1, 2, 3}
			i, zero := 5, 0
			negative := -1
			var m map[string]int
			var p *point
			var v any = "text"
			var ch chan int
			arr := &[3]int{}
			for _, c := range []struct {
				f    func()
				want string
			}{
				{func() { _ = xs[i] }, "runtime error: index out of range [5] with length 3"},
				{func() { _ = xs[1:i] }, "runtime error: slice bounds out of range [:5] with capacity 3"},
				{func() { _ = arr[i] }, "runtime error: index out of range [5] with length 3"},
				{func() { _ = 1 / zero }, "runtime error: integer divide by zero"},
				{func() { _ = uint(1) / uint(zero) }, "runtime error: integer divide by zero"},
				{func() { _ = 1 % zero }, "runtime error: integer divide by zero"},
				{func() { _ = uint(1) % uint(zero) }, "runtime error: integer divide by zero"},
				{func() { _ = 1 << negative }, "runtime error: negative shift amount"},
				{func() { _ = uint(1) >> negative }, "runtime error: negative shift amount"},
				{func() { _, _ = bits.Div64(1, 1, 1) }, "runtime error: integer overflow"},
				{func() { _, _ = bits.Div32(1, 1, 0) }, "runtime error: integer divide by zero"},
				{func() { _ = bits.Rem(1, 1, 0) }, "runtime error: integer divide by zero"},
				{func() { m["a"] = 1 }, "assignment to entry in nil map"},
				{func() { _ = p.x }, "runtime error: invalid memory address or nil pointer dereference"},
				{func() { _ = v.(int) }, "interface conversion: interface {} is string, not int"},
				{func() { close(ch) }, "close of nil channel"},
			} {
				if got := runtimeFailure(c.f); got != c.want {
					panic(got)
				}
			}
		})
	}, schedtest.Options{})
}

// TestUnrecoveredRuntimeError checks that a runtime error that no
// deferred function recovers still fails the path with Go's text.
func TestUnrecoveredRuntimeError(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			xs := []int{1}
			i := 2
			safely(func() {})
			_ = xs[i]
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "index out of range [2] with length 1") {
		t.Fatal(err)
	}
}

// TestRecoveredRuntimeErrorLoop checks that recovering runtime errors in
// a loop without a scheduling point still reaches the instruction limit.
func TestRecoveredRuntimeErrorLoop(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			xs := []int{1}
			i := 2
			for {
				safely(func() { _ = xs[i] })
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if !errors.As(err, new(schedtest.Limitation)) || !strings.Contains(err.Error(), "no scheduling point") {
		t.Fatal(err)
	}
}

func TestTraceNil(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			var task *trace.Task
			var ctx context.Context
			panicProgram(a, nilText, func() { trace.NewTask(ctx, "nil") })
			panicProgram(a, nilText, func() { task.End() })
			reached := false
			panicProgram(a, nilText, func() { defer task.End(); reached = true })
			if !reached {
				panic("early End")
			}
		})
	}, schedtest.Options{})
}

func TestTraceRegionUnsupported(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) { var r *trace.Region; r.End() })
	})
	if err == nil {
		t.Error("accepted Region.End as Task.End")
	}
}
