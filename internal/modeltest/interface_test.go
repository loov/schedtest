package modeltest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

// texter holds an error without being the built-in error interface.
type texter interface{ Error() string }

// unwrapper matches errors created by fmt.Errorf with a single %w.
type unwrapper interface{ Unwrap() error }

// TestBuiltinValuesInInterfaces checks that built-in errors and contexts keep
// their identity and method sets when held by other interface types.
func TestBuiltinValuesInInterfaces(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		var stored atomic.Value
		s.Go("", func(*schedtest.Actor) {
			var e texter = errors.New("boom")
			if e.Error() != "boom" {
				panic("custom interface")
			}
			var x any = e
			err, ok := x.(error)
			if !ok || err.Error() != "boom" {
				panic("assert node")
			}
			if _, ok := x.(unwrapper); ok {
				panic("errors.New has no Unwrap")
			}
			x = fmt.Errorf("w: %w", err)
			if u, ok := x.(unwrapper); !ok || u.Unwrap() != err {
				panic("wrap")
			}
			x = io.EOF
			if err, ok := x.(error); !ok || err.Error() != "EOF" {
				panic("assert sentinel")
			}
			x = context.DeadlineExceeded
			if _, ok := x.(interface{ Timeout() bool }); !ok {
				panic("deadline")
			}
			x = context.Background()
			if _, ok := x.(error); ok {
				panic("context is not an error")
			}
			if _, ok := x.(context.Context); !ok {
				panic("context")
			}
			ctx := context.WithValue(context.Background(), io.EOF, 1)
			if ctx.Value(io.EOF) != 1 {
				panic("sentinel key")
			}
			stored.Store(errors.New("first"))
			stored.Store(err)
			if stored.Load() != err {
				panic("atomic error")
			}
		})
	}, schedtest.Options{})
}

// tagged holds an interface field, so == on it compares dynamic types.
type tagged struct {
	n int
	v any
}

// TestBuiltinValueFailures checks failures Go reports for built-in values in
// interfaces.
func TestBuiltinValueFailures(t *testing.T) {
	for _, tc := range []struct {
		want  string
		setup func(*schedtest.Scenario)
	}{
		{"read: boom EOF context canceled <nil>", func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				err := errors.New("boom")
				a.Fatalf("read: %v %v %v %v", err, io.EOF, context.Canceled, nil)
			})
		}},
		{"forwarded 3 x", func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				fail := func(format string, args ...any) { a.Fatalf(format, args...) }
				fail("forwarded %d %s", 3, "x")
			})
		}},
		{"panic: stop", func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var x any = "stop"
				if x == any("stop") {
					panic(x)
				}
			})
		}},
		{"comparing uncomparable type []int", func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var x, y any = []int{1}, []int{1}
				if x == any(1) {
					panic("different types compare unequal")
				}
				if x != y {
					panic("unreachable")
				}
			})
		}},
		{"comparing uncomparable type []int", func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var v atomic.Value
				v.Store([]int{1})
				if v.CompareAndSwap(nil, []int{2}) {
					panic("nil old must not match")
				}
				v.CompareAndSwap([]int{1}, []int{2})
			})
		}},
		{"comparing uncomparable type []int", func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				// Fields compare in order and stop at the first difference.
				x, y := tagged{1, []int{1}}, tagged{2, []int{1}}
				if x == y {
					panic("unreachable")
				}
				y.n = 1
				if x == y {
					panic("unreachable")
				}
			})
		}},
		{"comparing uncomparable type []int", func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				x, y := [2]any{1, []int{1}}, [2]any{1, []int{1}}
				if x != y {
					panic("unreachable")
				}
			})
		}},
		{"inconsistently typed value into Value", func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var v atomic.Value
				v.Store(errors.New("a"))
				v.Store(fmt.Errorf("b: %w", io.EOF))
			})
		}},
		{"inconsistently typed value into Value", func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				// The two deadline errors have different Go types.
				var v atomic.Value
				v.Store(context.DeadlineExceeded)
				v.Store(os.ErrDeadlineExceeded)
			})
		}},
		{"method Error of a built-in error", func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var e texter = errors.New("boom")
				defer e.Error()
			})
		}},
	} {
		m, err := schedtest.Compile(tc.setup)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("want %q, got %v", tc.want, err)
		}
	}
}

// TestLockerInInterfaces checks that a *sync.Mutex held as sync.Locker
// keeps its dynamic type when it moves to another interface or is
// asserted, and still works as a Cond's lock.
func TestLockerInInterfaces(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		var mu sync.Mutex
		s.Go("", func(*schedtest.Actor) {
			var l sync.Locker = &mu
			if m, ok := l.(*sync.Mutex); !ok || m != &mu {
				panic("Locker to *sync.Mutex")
			}
			if _, ok := l.(context.Context); ok {
				panic("Locker to context.Context")
			}
			var x any = l
			if m, ok := x.(*sync.Mutex); !ok || m != &mu {
				panic("any to *sync.Mutex")
			}
			back, ok := x.(sync.Locker)
			if !ok || back != l {
				panic("any to sync.Locker")
			}
			c := sync.NewCond(back)
			mu.Lock()
			c.Signal()
			mu.Unlock()
		})
	}, schedtest.Options{})
}

// TestLockerFailureText checks that a Locker printed by Fatal names its
// dynamic type.
func TestLockerFailureText(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		s.Go("", func(a *schedtest.Actor) {
			var l sync.Locker = &mu
			a.Fatal(l)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "(*sync.Mutex)") {
		t.Fatalf("expected (*sync.Mutex) in the failure, got %v", err)
	}
}

type timeouter interface{ Timeout() bool }

// TestInterfaceWordKinds asserts every representation of an interface
// word against the interfaces and concrete types that tell them apart.
func TestInterfaceWordKinds(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		var mu sync.Mutex
		s.Go("", func(*schedtest.Actor) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var l sync.Locker = &mu
			values := []any{nil, 1, errors.New("e"), fmt.Errorf("w: %w", io.EOF), io.EOF, context.DeadlineExceeded, os.ErrDeadlineExceeded, context.Background(), ctx, l}
			want := []int{0, 0, 1, 1, 1, 5, 5, 2, 2, 8}
			for i, x := range values {
				got := 0
				if _, ok := x.(error); ok {
					got |= 1
				}
				if _, ok := x.(context.Context); ok {
					got |= 2
				}
				if _, ok := x.(timeouter); ok {
					got |= 4
				}
				if _, ok := x.(*sync.Mutex); ok {
					got |= 8
				}
				if got != want[i] {
					panic("value " + strconv.Itoa(i) + ": got " + strconv.Itoa(got))
				}
			}
		})
	}, schedtest.Options{})
}
