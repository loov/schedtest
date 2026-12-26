package modeltest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// recoverer has a method that recovers, which programs reach through the
// wrappers of method values, method expressions and embedding.
type recoverer struct{ got any }

func (r *recoverer) stop() { r.got = recover() }

type embedsRecoverer struct{ *recoverer }

type stopper interface{ stop() }

type embedsStopper struct{ stopper }

// recoveredText runs f and returns the text it panicked with. Go panics with a
// runtime.Error or, in the standard library, with a string.
func recoveredText(f func()) (text string) {
	defer func() {
		switch r := recover().(type) {
		case runtime.Error:
			text = "runtime " + r.Error()
		case string:
			text = r
		}
	}()
	f()
	return "no panic"
}

// bindError makes a method value of a type parameter.
func bindError[T error](err T) { f := err.Error; _ = f() }

type valueError struct{ text string }

func (e valueError) Error() string { return e.text }

// panicProgram fails the actor when f does not panic with want.
func panicProgram(a *schedtest.Actor, want string, f func()) {
	if got := recoveredText(f); got != want {
		a.Fatalf("want %q, got %q", want, got)
	}
}

type boxOf[T any] struct{ xs []T }

// opaque hides the dynamic type of an interface from the compiler.
//
//go:noinline
func opaque[T any](x T) T { return x }

const nilText = "runtime runtime error: invalid memory address or nil pointer dereference"

// multiError has an uncomparable type, so errors.Is never compares it.
type multiError []error

func (multiError) Error() string { return "multi" }

type unwrapMulti []error

func (unwrapMulti) Error() string     { return "multi" }
func (m unwrapMulti) Unwrap() []error { return m }

type wrapError struct{ err error }

func (e *wrapError) Error() string { return "wrapped" }
func (e *wrapError) Unwrap() error { return e.err }

type formatError struct{}

func (formatError) Error() string { return "error" }

func (formatError) Format(s fmt.State, verb rune) { io.WriteString(s, "formatted") }

// badError panics in Error, which fmt recovers.
type badError struct{ text bool }

func (e *badError) Error() string {
	if e.text {
		panic("boom")
	}
	return []string{}[0]
}

type (
	grade     int
	levelName string
	onOff     bool
)

// anyBox is comparable, but its field can hold an uncomparable value.
type anyBox struct{ v any }

// nilPanic recovers from panic(nil), whose text depends on the Go version.
func nilPanic(s *schedtest.Scenario, want string) {
	s.Go("", func(a *schedtest.Actor) {
		panicProgram(a, "runtime "+want, func() { panic(nil) })
	})
}

func TestNilPanic(t *testing.T) {
	m, err := schedtest.CompileCase(new(runtime.PanicNilError).Error(), nilPanic)
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

// lockChange names the kinds of the locks that a Cond has before and
// after another actor replaces c.L during Wait.
type lockChange struct{ from, to string }

// condLocks returns the old and new lock of a lockChange. The new one is
// nil for "nil".
func condLocks(k lockChange) (sync.Locker, sync.Locker) {
	old, _ := lockers(k.from)
	if k.to == "nil" {
		return old, nil
	}
	next, _ := lockers(k.to)
	return old, next
}

// replaceFreeCondLock holds the old lock until Wait returns, which takes
// the new lock or panics on nil.
func replaceFreeCondLock(s *schedtest.Scenario, k lockChange) {
	old, next := condLocks(k)
	c := sync.NewCond(old)
	waiting, done := make(chan int), make(chan int)
	s.Go("wait", func(a *schedtest.Actor) {
		c.L.Lock()
		close(waiting)
		if got := recoveredText(c.Wait); next == nil && got != nilText || next != nil && got != "no panic" {
			a.Fatal(got)
		}
		close(done)
		if next != nil {
			next.Unlock()
		}
	})
	s.Go("wake", func(*schedtest.Actor) {
		<-waiting
		old.Lock()
		c.L = next
		c.Broadcast()
		<-done
		old.Unlock()
	})
}

// replaceHeldCondLock holds the new lock past the wakeup.
func replaceHeldCondLock(s *schedtest.Scenario, k lockChange) {
	old, next := condLocks(k)
	c := sync.NewCond(old)
	waiting, done := make(chan int), make(chan int)
	s.Go("wait", func(a *schedtest.Actor) {
		c.L.Lock()
		close(waiting)
		c.Wait()
		if !isClosed(done) {
			a.Fatal("took the new lock while the waker held it")
		}
		c.L.Unlock()
	})
	s.Go("wake", func(a *schedtest.Actor) {
		<-waiting
		old.Lock()
		next.Lock()
		c.L = next
		c.Broadcast()
		old.Unlock()
		a.Step("hold")
		close(done)
		next.Unlock()
	})
}

// TestCondLockChange gives a Cond another lock while an actor waits. Go
// locks whatever c.L holds after the wakeup. A *sync.Mutex takes the fused
// step of Wait and an RWMutex the call through the Locker, so each case
// starts and ends with either. The native runner cannot run
// replaceHeldCondLock, because it does not schedule an actor that waits
// for a held mutex.
func TestCondLockChange(t *testing.T) {
	kinds := []string{"Mutex", "RWMutex", "nil"}
	for _, from := range kinds[:2] {
		for _, to := range kinds {
			k := lockChange{from, to}
			t.Run(from+" to "+to, func(t *testing.T) {
				_, err := schedtest.Explore(t, func(s *schedtest.Scenario) { replaceFreeCondLock(s, k) }, schedtest.Options{})
				if err != nil {
					t.Fatalf("native: %v", err)
				}
				setups := []func(*schedtest.Scenario, lockChange){replaceFreeCondLock}
				if to != "nil" {
					setups = append(setups, replaceHeldCondLock)
				}
				for _, setup := range setups {
					for _, shared := range []bool{false, true} {
						m, err := schedtest.CompileCaseWithConfig(schedtest.ModelConfig{SharedMemory: shared}, k, setup)
						if err != nil {
							t.Fatal(err)
						}
						if _, err := m.Explore(schedtest.Options{Exhaustive: !shared}); err != nil {
							t.Errorf("shared memory %v: %v", shared, err)
						}
					}
				}
			})
		}
	}
}

// TestCondLockAfterWakeup gives a Cond a held lock after the wakeup. The
// fused step of Wait has read L at the wakeup, so the model refuses it.
func TestCondLockAfterWakeup(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu, other sync.Mutex
		c := sync.NewCond(&mu)
		waiting := make(chan int)
		s.Go("wait", func(*schedtest.Actor) {
			mu.Lock()
			close(waiting)
			c.Wait()
			c.L.Unlock()
		})
		s.Go("wake", func(a *schedtest.Actor) {
			<-waiting
			mu.Lock()
			c.Broadcast()
			other.Lock()
			c.L = &other
			mu.Unlock()
			a.Step("hold")
			other.Unlock()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if !errors.As(err, new(schedtest.Limitation)) || !strings.Contains(err.Error(), "L changed after the wakeup") {
		t.Fatal(err)
	}
}

// TestNilFuncStarts starts a nil callback, which is fatal in Go when the
// goroutine starts, and WaitGroup.Go with nil, whose goroutine panics. The
// native runner would crash with them. A stopped callback in
// TestGoBehavior never starts.
func TestNilFuncStarts(t *testing.T) {
	for name, tc := range map[string]struct {
		want  string
		setup func(*schedtest.Scenario)
	}{
		"timer": {"go of nil func value", func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				time.AfterFunc(time.Second, nil)
				time.Sleep(2 * time.Second)
			})
		}},
		"cancel": {"go of nil func value", func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				ctx, cancel := context.WithCancel(context.Background())
				context.AfterFunc(ctx, nil)
				a.Step("registered")
				cancel()
			})
		}},
		"canceled": {"go of nil func value", func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				context.AfterFunc(ctx, nil)
			})
		}},
		"deadline": {"go of nil func value", func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				context.AfterFunc(ctx, nil)
				time.Sleep(2 * time.Second)
			})
		}},
		"cancel before a failure": {"go of nil func value", func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				ctx, cancel := context.WithCancel(context.Background())
				context.AfterFunc(ctx, nil)
				defer func() { _ = recover() }()
				cancel()
				a.Fatal("ran on after a fatal error")
			})
		}},
		"canceled before a failure": {"go of nil func value", func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				context.AfterFunc(ctx, nil)
				a.Fatal("ran on after a fatal error")
			})
		}},
		"deferred cancel": {"go of nil func value", func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				ctx, cancel := context.WithCancel(context.Background())
				context.AfterFunc(ctx, nil)
				defer func() { a.Fatal("ran on after a fatal error") }()
				defer cancel()
			})
		}},
		"go cancel": {"go of nil func value", func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				ctx, cancel := context.WithCancel(context.Background())
				context.AfterFunc(ctx, nil)
				go cancel()
			})
		}},
		"failure before the timer": {"first", func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				time.AfterFunc(0, nil)
				a.Fatal("first")
			})
		}},
		"failure before the callbacks": {"first", func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				for range 5 {
					time.AfterFunc(0, func() {})
				}
				a.Fatal("first")
			})
		}},
		"WaitGroup.Go": {nilText[len("runtime "):], func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				defer func() {
					if recover() != nil {
						a.Fatal("the parent recovered the panic of the child")
					}
				}()
				var wg sync.WaitGroup
				wg.Go(nil)
				wg.Wait()
			})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := schedtest.Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{})
			if err == nil || errors.As(err, new(schedtest.Limitation)) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

// TestGoBehavior runs small programs on the native runner and in the
// interpreter and requires the same outcome from both. A program checks
// Go's behavior itself and calls Fatal when it sees anything else, so
// the native run also shows that the check describes Go. A program with
// want must fail with that text on both runners. The interpreter may
// refuse a program it would get wrong, which limited records.
func TestGoBehavior(t *testing.T) {
	for _, tc := range []struct {
		name    string
		want    string
		limited bool // the interpreter rejects the program
		setup   func(*schedtest.Scenario)
	}{
		{name: "defer close of closed channel", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() {
					ch := make(chan int)
					defer close(ch)
					close(ch)
				}) {
					a.Fatal("close did not panic")
				}
			})
		}},
		{name: "bounds errors", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				const index, bounds = "runtime runtime error: index out of range ", "runtime runtime error: slice bounds out of range "
				xs, arr, text := make([]int, 2, 3), [3]int{}, "abc"
				neg, five, large, small := -1, 5, uint64(1<<63+1), uint8(200)
				array := func() [3]int { return arr }
				panicProgram(a, index+"[-1]", func() { _ = xs[neg] })
				panicProgram(a, index+"[-1]", func() { _ = arr[neg] })
				panicProgram(a, index+"[-1]", func() { _ = array()[neg] })
				panicProgram(a, index+"[-1]", func() { _ = text[neg] })
				panicProgram(a, index+"[5] with length 2", func() { _ = xs[five] })
				panicProgram(a, index+"[200] with length 2", func() { _ = xs[small] })
				panicProgram(a, index+"[9223372036854775809] with length 2", func() { _ = xs[large] })
				panicProgram(a, index+"[9223372036854775809] with length 3", func() { _ = arr[large] })
				panicProgram(a, index+"[9223372036854775809] with length 3", func() { _ = text[large] })
				panicProgram(a, bounds+"[:5] with capacity 3", func() { _ = xs[:five] })
				panicProgram(a, bounds+"[:5] with length 3", func() { _ = arr[:five] })
				panicProgram(a, bounds+"[:5] with length 3", func() { _ = text[:five] })
				panicProgram(a, bounds+"[:-1]", func() { _ = arr[:neg] })
				panicProgram(a, bounds+"[-1:]", func() { _ = xs[neg:] })
				panicProgram(a, bounds+"[5:3]", func() { _ = arr[five:] })
				panicProgram(a, bounds+"[5:2]", func() { _ = xs[five:] })
				panicProgram(a, bounds+"[:9223372036854775809] with capacity 3", func() { _ = xs[:large] })
				panicProgram(a, bounds+"[:9223372036854775809] with length 3", func() { _ = text[:large] })
				panicProgram(a, bounds+"[9223372036854775809:3]", func() { _ = text[large:] })
				panicProgram(a, bounds+"[::5] with capacity 3", func() { _ = xs[:1:five] })
				panicProgram(a, bounds+"[::5] with length 3", func() { _ = arr[:1:five] })
				panicProgram(a, bounds+"[::-1]", func() { _ = arr[:1:neg] })
				panicProgram(a, bounds+"[:9223372036854775809:3]", func() { _ = arr[:large:3] })
				panicProgram(a, bounds+"[:-1:]", func() { _ = arr[:neg:3] })
				panicProgram(a, bounds+"[-1::]", func() { _ = arr[neg:2:3] })
				panicProgram(a, bounds+"[5:2:]", func() { _ = arr[five:2:3] })
			})
		}},
		{name: "percent sign with an operand index", limited: true, setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				err := fmt.Errorf("%[2]% %w", syscall.EINVAL, syscall.EPERM)
				if !errors.Is(err, syscall.EPERM) {
					a.Fatal(err)
				}
			})
		}},
		{name: "%w without an operand", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				format := "%d %w" // vet rejects the constant
				err := fmt.Errorf(format, 1)
				if _, wraps := err.(interface{ Unwrap() error }); wraps || err.Error() != "1 %!w(MISSING)" {
					a.Fatal(err)
				}
				nothing := fmt.Errorf("%w", nil)
				if _, wraps := nothing.(interface{ Unwrap() error }); !wraps || errors.Unwrap(nothing) != nil {
					a.Fatal(nothing)
				}
			})
		}},
		{name: "type names in panics", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				type local struct{}
				uncomparable := func(want string, x any) {
					panicProgram(a, "runtime runtime error: comparing uncomparable type "+want, func() { _ = x == x })
				}
				uncomparable("[]interface {}", []any{1})
				uncomparable("[]uint8", []byte{1})
				uncomparable("[]error", []error{nil})
				uncomparable("map[string]interface {}", map[string]any{})
				uncomparable("[2][]int32", [2][]rune{})
				uncomparable("struct { a int; b []int }", struct {
					a int
					b []int
				}{})
				uncomparable("struct { modeltest.multiError; N int \"k:\\\"v\\\"\" }", struct {
					multiError
					N int `k:"v"`
				}{})
				uncomparable("func()", func() {})
				uncomparable("func(int, ...string) (bool, error)", func(int, ...string) (bool, error) { return false, nil })
				uncomparable("[]func(modeltest.grade) *modeltest.point", []func(grade) *point{})
				uncomparable("[]chan (<-chan int)", []chan (<-chan int){})
				uncomparable("[]<-chan chan<- int", []<-chan chan<- int{})
				uncomparable("[]struct {}", []struct{}{})
				uncomparable("[]interface { Error() string; Unwrap() error }", []interface {
					Unwrap() error
					Error() string
				}{})
				uncomparable("[]interface { modeltest.stop() }", []interface{ stop() }{})
				uncomparable("modeltest.multiError", multiError{})
				uncomparable("modeltest.boxOf[int]", boxOf[int]{})
				uncomparable("modeltest.boxOf[github.com/loov/schedtest/internal/modeltest.point]", boxOf[point]{})
				uncomparable("modeltest.boxOf[[]interface {}]", boxOf[[]any]{})

				const conversion = "runtime interface conversion: "
				asserts := func(want string, x any) {
					panicProgram(a, conversion+"interface {} is "+want+", not modeltest.valueError", func() { _ = x.(valueError) })
				}
				asserts("*errors.errorString", errors.New("x"))
				asserts("*errors.errorString", io.EOF)
				asserts("*errors.errorString", fmt.Errorf("x"))
				asserts("*fmt.wrapError", fmt.Errorf("%w", io.EOF))
				asserts("*errors.joinError", errors.Join(io.EOF))
				asserts("*errors.errorString", context.Canceled)
				asserts("context.deadlineExceededError", context.DeadlineExceeded)
				asserts("syscall.Errno", syscall.EINVAL)
				asserts("[]interface {}", []any{})
				panicProgram(a, conversion+"error is *errors.errorString, not modeltest.valueError", func() { _ = errors.New("x").(valueError) })
				panicProgram(a, conversion+"interface {} is nil, not modeltest.valueError", func() { var x any; _ = x.(valueError) })
				panicProgram(a, conversion+"*errors.errorString is not modeltest.stopper: missing method stop", func() {
					var x any = errors.New("x")
					_ = x.(stopper)
				})
				panicProgram(a, conversion+"interface {} is modeltest.local, not modeltest.local (types from different scopes)", func() {
					var x any = local{}
					func() {
						type local struct{ x int }
						_ = x.(local)
					}()
				})

				background := context.Background()
				canceled, cancel := context.WithCancel(background)
				defer cancel()
				timed, stop := context.WithTimeout(background, time.Hour)
				defer stop()
				child, stopChild := context.WithCancel(timed)
				defer stopChild()
				asserts("context.backgroundCtx", background)
				asserts("context.todoCtx", context.TODO())
				asserts("*context.cancelCtx", canceled)
				asserts("*context.timerCtx", timed)
				asserts("*context.cancelCtx", child)
				asserts("*context.valueCtx", context.WithValue(timed, grade(1), 1))
				asserts("context.withoutCancelCtx", context.WithoutCancel(timed))
			})
		}},
		{name: "defer close of nil channel", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() { var ch chan int; defer close(ch) }) {
					a.Fatal("close did not panic")
				}
			})
		}},
		{name: "defer Unlock of nil mutex", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() { var mu *sync.Mutex; defer mu.Unlock() }) {
					a.Fatal("Unlock did not panic")
				}
			})
		}},
		{name: "defer Unlock of nil RWMutex", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() { var mu *sync.RWMutex; defer mu.Unlock() }) {
					a.Fatal("Unlock did not panic")
				}
			})
		}},
		{name: "defer Done of nil WaitGroup", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() { var wg *sync.WaitGroup; defer wg.Done() }) {
					a.Fatal("Done did not panic")
				}
			})
		}},
		{name: "defer atomic through nil pointer", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() { var n *atomic.Int32; defer n.Add(1) }) {
					a.Fatal("Add did not panic")
				}
			})
		}},
		{name: "defer panics once and runs the rest", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				n := 0
				if !safely(func() {
					defer func() { n++ }()
					ch := make(chan int)
					defer close(ch)
					defer func() { n++ }()
					close(ch)
				}) || n != 2 {
					a.Fatalf("ran %d other deferred calls", n)
				}
			})
		}},
		{name: "unrecovered defer close", want: "close of closed channel", setup: func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				ch := make(chan int)
				defer close(ch)
				safely(func() {})
				close(ch)
			})
		}},
		{name: "recovered panic during Goexit", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				func() {
					defer func() { recover() }()
					defer func() { panic(1) }()
					runtime.Goexit()
				}()
				a.Fatal("the recovery canceled Goexit")
			})
		}},
		{name: "recovered panic during Goexit in a caller", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				func() {
					defer func() { recover() }()
					func() {
						defer func() { panic(1) }()
						runtime.Goexit()
					}()
				}()
				a.Fatal("the recovery canceled Goexit")
			})
		}},
		{name: "recover inside a call deferred by Goexit", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				func() {
					defer func() {
						if !safely(func() { panic(1) }) {
							a.Fatal("recover missed the panic")
						}
					}()
					runtime.Goexit()
				}()
				a.Fatal("the recovery canceled Goexit")
			})
		}},
		{name: "unrecovered panic during Goexit", want: "late", setup: func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				defer func() { panic("late") }()
				runtime.Goexit()
			})
		}},
		{name: "recover in a method value", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				r := &recoverer{}
				func() {
					f := r.stop
					defer f()
					panic("x")
				}()
				if r.got != "x" {
					a.Fatal("missed the panic")
				}
			})
		}},
		{name: "recover in a method expression", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				r := &recoverer{}
				func() {
					f := (*recoverer).stop
					defer f(r)
					panic("x")
				}()
				if r.got != "x" {
					a.Fatal("missed the panic")
				}
			})
		}},
		{name: "recover in a promoted method", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				r := &recoverer{}
				var s stopper = embedsRecoverer{r}
				func() {
					defer s.stop()
					panic("x")
				}()
				if r.got != "x" {
					a.Fatal("missed the panic")
				}
			})
		}},
		{name: "recover in a method value below the deferred call", want: "x", setup: func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				r := &recoverer{}
				defer func() {
					f := r.stop
					f()
				}()
				panic("x")
			})
		}},
		{name: "recover nil function call", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				panicProgram(a, nilText, func() { var f func(); f() })
			})
		}},
		{name: "recover nil interface call", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				panicProgram(a, nilText, func() { var err error; _ = err.Error() })
			})
		}},
		{name: "recover method value of nil interface", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var err error
				var st stopper
				var nested embedsStopper
				panicProgram(a, nilText, func() { f := err.Error; _ = f() })
				panicProgram(a, nilText, func() { _ = err.Error })
				panicProgram(a, nilText, func() { defer st.stop() })
				panicProgram(a, nilText, func() { f := nested.stop; f() })
				panicProgram(a, nilText, func() { f := embedsStopper.stop; f(nested) })
				panicProgram(a, nilText, func() { bindError(err) })
				panicProgram(a, "runtime interface conversion: interface is nil, not error", func() { _ = err.(error) })
				panicProgram(a, "runtime interface conversion: interface is nil, not error", func() { f := err.(error).Error; _ = f() })
			})
		}},
		{name: "recover nil array index", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				panicProgram(a, nilText, func() { var p *[3]int; i := a.Choose("i", 2); p[i] = 1 })
			})
		}},
		{name: "recover nil array slice", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				panicProgram(a, nilText, func() { var p *[3]int; xs := p[:]; a.Fatalf("%d", len(xs)) })
			})
		}},
		{name: "recover nil lock", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				panicProgram(a, nilText, func() { var mu *sync.Mutex; mu.Lock() })
				panicProgram(a, nilText, func() { var mu *sync.RWMutex; mu.RLock() })
				panicProgram(a, nilText, func() { var mu *sync.Mutex; mu.TryLock() })
				panicProgram(a, nilText, func() { var mu *sync.RWMutex; mu.TryLock() })
				panicProgram(a, nilText, func() { var mu *sync.RWMutex; mu.TryRLock() })
				panicProgram(a, nilText, func() { var c *sync.Cond; c.Broadcast() })
			})
		}},
		{name: "recover nil cancel function", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				panicProgram(a, nilText, func() { var cancel context.CancelFunc; cancel() })
			})
		}},
		{name: "recover value method on nil pointer", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() { var p *valueError; var err error = p; _ = err.Error() }) {
					a.Fatal("Error did not panic")
				}
				// opaque stops the compiler from calling the method
				// directly, which panics with nilText.
				const pkg = "github.com/loov/schedtest/internal/modeltest"
				panicProgram(a, "runtime value method "+pkg+".valueError.Error called using nil *valueError pointer", func() { _ = opaque[error]((*valueError)(nil)).Error() })
				panicProgram(a, "runtime value method "+pkg+".box[...].Error called using nil *box[...] pointer", func() { _ = opaque[error]((*box[time.Duration])(nil)).Error() })
				panicProgram(a, "runtime value method "+pkg+".box[...].Error called using nil *box[...] pointer", func() { _ = opaque((*box[int]).Error)(nil) })
				panicProgram(a, nilText, func() { _ = opaque((*box[int])(nil)).Error() })
			})
		}},
		{name: "stopped nil callbacks", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				ctx, cancel := context.WithCancel(context.Background())
				stop := context.AfterFunc(ctx, nil)
				if !time.AfterFunc(time.Second, nil).Stop() || !stop() {
					a.Fatal("Stop found nothing to stop")
				}
				cancel()
			})
		}},
		{name: "recover negative channel capacity", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				panicProgram(a, "runtime makechan: size out of range", func() { n := -a.Choose("n", 1) - 1; _ = make(chan int, n) })
			})
		}},
		{name: "recover negative WaitGroup counter", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				panicProgram(a, "sync: negative WaitGroup counter", func() { var wg sync.WaitGroup; wg.Done() })
			})
		}},
		{name: "Once is done after a nil function", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var once sync.Once
				panicProgram(a, nilText, func() { once.Do(nil) })
				once.Do(func() { a.Fatal("ran again") })
			})
		}},
		{name: "Once is done after a panic", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var once sync.Once
				if !safely(func() { once.Do(func() { panic("x") }) }) {
					a.Fatal("no panic")
				}
				once.Do(func() { a.Fatal("ran again") })
			})
		}},
		{name: "Once reset while a panic unwinds", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var once sync.Once
				if !safely(func() {
					defer func() {
						once = sync.Once{}
						panic("again")
					}()
					once.Do(func() { panic("x") })
				}) {
					a.Fatal("no panic")
				}
				ran := false
				once.Do(func() { ran = true })
				if !ran {
					a.Fatal("the new Once was done")
				}
			})
		}},
		{name: "WaitGroup keeps a negative counter", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				const text = "sync: negative WaitGroup counter"
				var wg sync.WaitGroup
				panicProgram(a, text, wg.Done)
				wg.Add(1)
				wg.Wait()
				panicProgram(a, text, func() { wg.Add(-2) })
				panicProgram(a, text, func() { wg.Add(1) })
				wg.Add(1)
				wg.Wait()
			})
		}},
		{name: "objects work after a recovered panic", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				ch := make(chan int, 1)
				ch <- 1
				close(ch)
				panicProgram(a, "runtime send on closed channel", func() { ch <- 2 })
				panicProgram(a, "runtime close of closed channel", func() { close(ch) })
				if x, ok := <-ch; x != 1 || !ok {
					a.Fatal("lost a value")
				}
				if _, ok := <-ch; ok {
					a.Fatal("the channel holds another value")
				}

				var v atomic.Value
				v.Store(1)
				panicProgram(a, "sync/atomic: store of inconsistently typed value into Value", func() { v.Store("x") })
				if v.Swap(2) != 1 || v.Load() != 2 {
					a.Fatal("wrong atomic.Value")
				}

				var none map[int]int
				panicProgram(a, "runtime assignment to entry in nil map", func() { none[1] = 1 })
				if len(none) != 0 || none[1] != 0 {
					a.Fatal("wrong map")
				}

				tick := time.NewTicker(time.Hour)
				panicProgram(a, "non-positive interval for Ticker.Reset", func() { tick.Reset(0) })
				tick.Reset(time.Hour)
				tick.Stop()

				ctx, cancel := context.WithCancel(context.Background())
				panicProgram(a, "nil key", func() { _ = context.WithValue(ctx, any(nil), 1) })
				cancel()
				if ctx.Err() != context.Canceled {
					a.Fatal("not canceled")
				}

				xs := make([]int, 1, 2)
				panicProgram(a, "runtime runtime error: index out of range [1] with length 1", func() { xs[a.Choose("i", 1)+1] = 1 })
				if xs = append(xs, 2); len(xs) != 2 || xs[1] != 2 {
					a.Fatal("wrong slice")
				}
			})
		}},
		{name: "panic texts name types without their path", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				panicProgram(a, "runtime runtime error: comparing uncomparable type modeltest.multiError", func() {
					if x, y := any(multiError{}), any(multiError{}); x == y {
						a.Step("equal")
					}
				})
				panicProgram(a, "runtime interface conversion: interface is nil, not error", func() { var x any; _ = x.(error) })
				panicProgram(a, "runtime interface conversion: interface {} is nil, not int", func() { var x any; _ = x.(int) })
				panicProgram(a, "runtime interface conversion: error is nil, not modeltest.valueError", func() { var x error; _ = x.(valueError) })
			})
		}},
		{name: "recover atomic.Value misuse", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var v atomic.Value
				panicProgram(a, "sync/atomic: store of nil value into Value", func() { v.Store(nil) })
				panicProgram(a, "sync/atomic: compare and swap of inconsistently typed values", func() { v.CompareAndSwap(1, "x") })
				v.Store(1)
				panicProgram(a, "sync/atomic: store of inconsistently typed value into Value", func() { v.Store("x") })
				panicProgram(a, "sync/atomic: swap of inconsistently typed value into Value", func() { v.Swap("x") })
			})
		}},
		{name: "recover negative counts", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				n := -a.Choose("n", 1) - 1
				panicProgram(a, "cannot be negative", func() { _ = slices.Grow([]int{1}, n) })
				panicProgram(a, "strings: negative Repeat count", func() { _ = strings.Repeat("x", n) })
				panicProgram(a, "strings: Repeat output length overflow", func() { _ = strings.Repeat("xx", math.MaxInt) })
			})
		}},
		{name: "recover ticker misuse", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				panicProgram(a, "non-positive interval for NewTicker", func() { time.NewTicker(0) })
				tick := time.NewTicker(time.Hour)
				panicProgram(a, "non-positive interval for Ticker.Reset", func() { tick.Reset(0) })
				tick.Stop()
				panicProgram(a, "time: Stop called on uninitialized Timer", func() { new(time.Timer).Stop() })
				new(time.Ticker).Stop()
			})
		}},
		{name: "recover errors.As target checks", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				err := errors.New("x")
				var target any
				panicProgram(a, "errors: target cannot be nil", func() { errors.As(err, target) })
				panicProgram(a, "errors: target must be a non-nil pointer", func() { target = 1; errors.As(err, target) })
				panicProgram(a, "errors: *target must be interface or implement error", func() { target = new(int); errors.As(err, target) })
			})
		}},
		{name: "recover context argument checks", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var parent context.Context
				panicProgram(a, "cannot create context from nil parent", func() { _, cancel := context.WithCancel(parent); cancel() })
				panicProgram(a, "cannot create context from nil parent", func() { _ = context.WithValue(parent, nil, 1) })
				var key any
				panicProgram(a, "nil key", func() { _ = context.WithValue(context.Background(), key, 1) })
				panicProgram(a, "key is not comparable", func() { key = []int{1}; _ = context.WithValue(context.Background(), key, 1) })
			})
		}},
		{name: "recover runtime error only in an interface method", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				r := &recoverer{}
				var s stopper = r
				func() {
					defer s.stop()
					xs := []int{}
					xs[a.Choose("i", 1)]++
				}()
				if _, ok := r.got.(runtime.Error); !ok {
					a.Fatal("missed the panic")
				}
			})
		}},
		{name: "recover panic of a nil error", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() { var err error; panic(err) }) {
					a.Fatal("recover returned nil")
				}
				var got any
				func() {
					defer func() { got = recover() }()
					panic(nil)
				}()
				if _, ok := got.(runtime.Error); !ok {
					a.Fatal("recover did not return a runtime error")
				}
			})
		}},
		{name: "recover panic of a zero value", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var got any
				func() {
					defer func() { got = recover() }()
					panic(0)
				}()
				if got != 0 {
					a.Fatal("wrong value")
				}
			})
		}},
		{name: "unrecovered nil panic", want: "panic called with nil argument", setup: func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var err error
				panic(err)
			})
		}},
		{name: "longest timer", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				tm := time.NewTimer(math.MaxInt64)
				if !tm.Stop() {
					a.Fatal("the timer fired")
				}
				tick := time.NewTicker(math.MaxInt64)
				tick.Stop()
			})
		}},
		{name: "longest context timeout", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				ctx, cancel := context.WithTimeout(context.Background(), math.MaxInt64)
				if ctx.Err() != nil {
					a.Fatal("expired")
				}
				cancel()
			})
		}},
		{name: "zero Time is long ago", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var last time.Time
				if time.Since(last) != math.MaxInt64 || time.Until(last) != math.MinInt64 {
					a.Fatalf("since %d, until %d", time.Since(last), time.Until(last))
				}
				now := time.Now()
				if now.Sub(last) != math.MaxInt64 || last.Sub(now) != math.MinInt64 || last.Sub(last) != 0 {
					a.Fatal("wrong difference")
				}
				if !last.Before(now) || last.After(now) || !now.After(last) || now.Compare(last) != 1 || last.Equal(now) {
					a.Fatal("wrong order")
				}
				if !last.IsZero() || now.IsZero() {
					a.Fatal("wrong zero")
				}
			})
		}},
		{name: "time near the zero Time", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var last time.Time
				next := last.Add(time.Hour)
				if next.IsZero() || next.Sub(last) != time.Hour || last.Sub(next) != -time.Hour || !next.Add(-time.Hour).IsZero() {
					a.Fatal("wrong difference")
				}
				if !next.Before(time.Now()) || !next.After(last) || time.Since(next) != math.MaxInt64 {
					a.Fatal("wrong order")
				}
				if early := last.Add(-time.Hour); !early.Before(last) || last.Sub(early) != time.Hour || early.IsZero() {
					a.Fatal("wrong earlier time")
				}
			})
		}},
		{name: "time arithmetic around now", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				now := time.Now()
				if d := now.Add(-time.Hour); now.Sub(d) != time.Hour || !d.Before(now) || time.Until(d) != -time.Hour || d.IsZero() {
					a.Fatal("wrong past")
				}
				never := now.Add(math.MaxInt64)
				if !never.After(now.Add(1000*time.Hour)) || never.Sub(now) != math.MaxInt64 || now.Sub(never) != -math.MaxInt64 {
					a.Fatal("wrong future")
				}
			})
		}},
		{name: "context deadline in the past", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				ctx, cancel := context.WithDeadline(context.Background(), time.Time{})
				defer cancel()
				if ctx.Err() != context.DeadlineExceeded {
					a.Fatal("not expired")
				}
				var last time.Time
				ctx, cancel = context.WithDeadline(context.Background(), last.Add(time.Hour))
				defer cancel()
				if d, ok := ctx.Deadline(); ctx.Err() != context.DeadlineExceeded || !ok || !d.Before(time.Now()) {
					a.Fatal("not expired")
				}
			})
		}},
		{name: "context deadline", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				now := time.Now()
				ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
				defer cancel()
				if d, ok := ctx.Deadline(); !ok || d.Sub(now) != time.Hour || ctx.Err() != nil {
					a.Fatal("wrong deadline")
				}
				if d, ok := context.Background().Deadline(); ok || !d.IsZero() {
					a.Fatal("unexpected deadline")
				}
			})
		}},
		{name: "errors.Is with an uncomparable target", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var target error = multiError{}
				if errors.Is(target, target) || errors.Is(&wrapError{target}, target) {
					a.Fatal("matched an uncomparable error")
				}
				target = unwrapMulti{io.EOF}
				if errors.Is(target, target) || !errors.Is(target, io.EOF) {
					a.Fatal("matched an uncomparable error")
				}
			})
		}},
		{name: "errors.Is of an errno and another error", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if errors.Is(syscall.EINVAL, io.EOF) || errors.Is(&wrapError{syscall.EINVAL}, io.EOF) || errors.Is(syscall.EINVAL, errors.New("x")) {
					a.Fatal("EINVAL matches")
				}
				if !errors.Is(&wrapError{syscall.EINVAL}, syscall.EINVAL) || errors.Is(&wrapError{syscall.EINVAL}, syscall.EPIPE) {
					a.Fatal("wrong errno")
				}
			})
		}},
		{name: "fmt names the operand type", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				for _, c := range []struct {
					format string
					arg    any
					want   string
				}{
					{"%s", 3, "%!s(int=3)"},
					{"%s", int8(-3), "%!s(int8=-3)"},
					{"%s", uint32(3), "%!s(uint32=3)"},
					{"%s", uint64(3), "%!s(uint64=3)"},
					{"%d", "x", "%!d(string=x)"},
					{"x", 3, "x%!(EXTRA int=3)"},
				} {
					if got := fmt.Sprintf(c.format, c.arg); got != c.want {
						a.Fatalf("got %s, want %s", got, c.want)
					}
				}
			})
		}},
		{name: "fmt keeps a percent sign before a verb letter", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				for _, c := range []struct {
					got, want string
				}{
					{fmt.Sprintf("%d%%!", grade(3)), "3%!"},
					{fmt.Sprintf("%s %d", "%!", grade(3)), "%! 3"},
					{fmt.Sprintf("%*d", grade(3), grade(4)), "  4"},
					{fmt.Sprintf("%x %t", levelName("a"), onOff(true)), "61 true"},
					{fmt.Errorf("90%%! %w", io.EOF).Error(), "90%! EOF"},
					{fmt.Errorf("100%%w: %w", io.EOF).Error(), "100%w: EOF"},
					{fmt.Errorf("%d: %w", grade(3), error(nil)).Error(), "3: %!w(<nil>)"},
				} {
					if c.got != c.want {
						a.Fatalf("got %s, want %s", c.got, c.want)
					}
				}
				if err := fmt.Errorf("100%%w: %w", io.EOF); !errors.Is(err, io.EOF) {
					a.Fatal("does not wrap")
				}
			})
		}},
		{name: "fmt names a named type in a verb error", limited: true, setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if got := fmt.Sprintf([]string{"%s"}[0], grade(3)); got != "%!s(modeltest.grade=3)" {
					a.Fatal(got)
				}
			})
		}},
		{name: "fmt names a named type without a verb", limited: true, setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if got := fmt.Sprintf([]string{"%d"}[0], 1, grade(3)); got != "1%!(EXTRA modeltest.grade=3)" {
					a.Fatal(got)
				}
			})
		}},
		{name: "fmt catches a panic in Error", limited: true, setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if got := fmt.Sprintf("%v", &badError{true}); got != "%!v(PANIC=Error method: boom)" {
					a.Fatal(got)
				}
			})
		}},
		{name: "fmt catches a runtime error in Error", limited: true, setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if got := fmt.Sprintf("%v", &badError{false}); !strings.HasPrefix(got, "%!v(PANIC=Error method: runtime error: index") {
					a.Fatal(got)
				}
			})
		}},
		{name: "Errorf wraps no other type", limited: true, setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if err := fmt.Errorf([]string{"%w"}[0], 3); err.Error() != "%!w(int=3)" || errors.Unwrap(err) != nil {
					a.Fatal(err.Error())
				}
			})
		}},
		{name: "time too far from the zero Time", limited: true, setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var last time.Time
				if next := last.Add(time.Hour); !next.Add(math.MaxInt64).After(next) {
					a.Fatal("time went back")
				}
			})
		}},
		{name: "fmt formats an errno with its verb", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if got := fmt.Sprintf("%d %x %v", syscall.EINVAL, syscall.EINVAL, syscall.EINVAL); got != fmt.Sprintf("22 %x ", syscall.EINVAL.Error())+syscall.EINVAL.Error() {
					a.Fatal(got)
				}
			})
		}},
		{name: "fmt prefers a Format method", limited: true, setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if got := fmt.Sprintf("%v", formatError{}); got != "formatted" {
					a.Fatal(got)
				}
			})
		}},
		{name: "fmt catches the panic of a nil error", limited: true, setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var err *wrapError
				if got := fmt.Sprintf("%v", error(err)); got != "wrapped" {
					a.Fatal(got)
				}
				var nilValue *valueError
				if got := fmt.Sprintf("%v", error(nilValue)); got != "<nil>" {
					a.Fatal(got)
				}
			})
		}},
		{name: "custom error without a verb", limited: true, setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if got := fmt.Sprintf([]string{"x"}[0], valueError{"y"}); got != "x%!(EXTRA modeltest.valueError=y)" {
					a.Fatal(got)
				}
			})
		}},
		{name: "compare boxed structs with an uncomparable field", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				x, y := any(anyBox{[]int{1}}), any(anyBox{[]int{1}})
				panicProgram(a, "runtime runtime error: comparing uncomparable type []int", func() {
					if x == y {
						a.Step("equal")
					}
				})
				x, y = any(anyBox{1}), any(anyBox{1})
				if x != y || x == any(anyBox{2}) || x == any(anyBox{"x"}) || any(anyBox{}) != any(anyBox{}) {
					a.Fatal("wrong comparison")
				}
				ctx := context.WithValue(context.Background(), anyBox{[]int{1}}, 1)
				panicProgram(a, "runtime runtime error: comparing uncomparable type []int", func() { ctx.Value(anyBox{[]int{1}}) })
			})
		}},
		{name: "sync.Map with an uncomparable key", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				var m sync.Map
				key := any([]int{1})
				for _, f := range []func(){
					func() { m.Store(key, 1) },
					func() { m.Load(key) },
					func() { m.LoadOrStore(key, 1) },
					func() { m.LoadAndDelete(key) },
					func() { m.Delete(key) },
					func() { m.Swap(key, 1) },
					func() { m.CompareAndSwap(key, 1, 2) },
					func() { m.CompareAndDelete(key, 1) },
					func() { m.Store(anyBox{key}, 1) },
				} {
					panicProgram(a, "runtime runtime error: hash of unhashable type []int", f)
				}
				m.Store(anyBox{1}, 1)
				if _, ok := m.Load(anyBox{1}); !ok {
					a.Fatal("missing key")
				}
			})
		}},
		{name: "platform integers wrap", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				one := a.Choose("one", 1) + 1
				n := math.MaxInt
				n += one
				if n != math.MinInt || -n != n || n/-one != n {
					a.Fatalf("int wrapped to %d", n)
				}
				u := uint(0)
				u -= uint(one)
				if u != math.MaxUint || u>>(bits.UintSize-1) != 1 || uintptr(0)-uintptr(one) != uintptr(math.MaxUint) {
					a.Fatalf("uint wrapped to %d", u)
				}
				if n := one << (bits.UintSize - 1) << 1; n != 0 {
					a.Fatalf("shifted to %d", n)
				}
				if bits.Len(u) != bits.UintSize || bits.UintSize != 32<<(^uint(0)>>63) {
					a.Fatal("wrong size")
				}
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(runner string, err error) {
				t.Helper()
				if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
					t.Errorf("%s: want %q, got %v", runner, tc.want, err)
				}
			}
			_, err := schedtest.Explore(t, tc.setup, schedtest.Options{})
			check("native", err)
			m, err := schedtest.Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				// Merging states would hide a program that never ends.
				_, err := m.Explore(schedtest.Options{Exhaustive: true})
				done <- err
			}()
			select {
			case err := <-done:
				if tc.limited {
					if !errors.As(err, new(schedtest.Limitation)) {
						t.Errorf("want a limitation, got %v", err)
					}
					return
				}
				check("interpreted", err)
			case <-time.After(time.Minute):
				t.Fatal("the interpreter hangs")
			}
		})
	}
}

func panicArg[T any](v T) { panic(v) }

func catchPanic(f func()) (v any) {
	defer func() { v = recover() }()
	f()
	return nil
}

func TestRecoveredPanicNilType(t *testing.T) {
	type alias = runtime.PanicNilError
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		s.Go("recover", func(a *schedtest.Actor) {
			var empty error
			once := sync.OnceFunc(func() { panicArg(empty) })
			for i := range 3 {
				f := once
				if i == 0 {
					f = func() { panic(nil) }
				}
				v := catchPanic(f)
				a.Step("recovered")
				p, ok := v.(*alias)
				if !ok || p == nil {
					panic("wrong nil panic type")
				}
				p.RuntimeError()
				if v.(runtime.Error).Error() != p.Error() {
					panic("wrong nil panic message")
				}
				if catchPanic(func() { panic(v) }) != v {
					panic("lost panic identity")
				}
			}
			if catchPanic(func() { panicArg((*int)(nil)) }) != (*int)(nil) {
				panic("typed nil changed")
			}
		})
	}, schedtest.Options{})
}

// The runtime gives recovered nil panics the same zero-sized allocation.
// A typed nil pointer still travels through panic unchanged.
func TestPanicNilIdentity(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("recover", func(a *schedtest.Actor) {
			type ptr = *runtime.PanicNilError
			first := catchPanic(func() { panic(nil) })
			for range 2 {
				a.Step("again")
				next := catchPanic(func() { panicArg[any](nil) })
				if first != next || first.(ptr) != next.(ptr) || first == ptr(nil) {
					panic("wrong nil panic identity")
				}
			}
			if catchPanic(func() { panicArg(ptr(nil)) }) == first {
				panic("typed nil changed")
			}
			type assertion = *runtime.TypeAssertionError
			bad := func() { _ = first.(int) }
			if catchPanic(bad).(assertion) == catchPanic(bad).(assertion) {
				panic("shared assertion panic")
			}
		})
	})
}
