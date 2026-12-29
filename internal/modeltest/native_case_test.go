package modeltest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/loov/schedtest"
)

func TestNativeCaseCopy(t *testing.T) {
	x := 1
	m, err := schedtest.CompileCase(&x, func(s *schedtest.Scenario, n *int) {
		s.Go("actor", func(a *schedtest.Actor) {
			if *n == 1 {
				a.Fatal("one")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	x = 2
	_, failure := m.Explore(schedtest.Options{})
	replay, err := m.ReplayNative(t, failure)
	if err != nil || !replay.Reproduced {
		t.Fatal(failure, replay.Native, err)
	}
}

type replayCounter struct{ N int }

func (x *replayCounter) Invariant() bool { return x.N < 2 }

func TestNativeCaseInvariant(t *testing.T) {
	x := &replayCounter{1}
	m, err := schedtest.CompileCase(x, func(s *schedtest.Scenario, x *replayCounter) {
		s.Invariant(func() bool { return x.N < 2 })
		s.Go("actor", func(*schedtest.Actor) { x.N++ })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(schedtest.Options{})
	for range 2 {
		replay, err := m.ReplayNative(t, failure)
		if err != nil || !replay.Reproduced || x.N != 1 {
			t.Fatal(failure, replay.Native, err)
		}
	}
}
func TestNativeCaseConfig(t *testing.T) {
	cfg := schedtest.ModelConfig{Replace: map[string]string{"modeltest.countSetup": "skipCount"}}
	m, err := schedtest.CompileCaseWithConfig(cfg, struct{}{}, countedLostUpdate)
	if err != nil {
		t.Fatal(err)
	}
	clear(cfg.Replace)
	_, failure := m.Explore(schedtest.Options{})
	for range 2 {
		replay, err := m.ReplayNative(t, failure)
		if err != nil || !slices.Equal(replay.Replacements, []string{"modeltest.countSetup"}) {
			t.Fatal(replay.Replacements, err)
		}
		replay.Replacements[0] = "changed"
	}
	src, err := os.ReadFile("native_case_test.go")
	if err != nil {
		t.Fatal(err)
	}
	cfg = schedtest.ModelConfig{Overlay: map[string][]byte{"native_case_test.go": src}}
	m, err = schedtest.CompileCaseWithConfig(cfg, struct{}{}, func(s *schedtest.Scenario, _ struct{}) { s.Go("actor", func(a *schedtest.Actor) { a.Fatal("bad") }) })
	if err != nil {
		t.Fatal(err)
	}
	clear(cfg.Overlay)
	_, failure = m.Explore(schedtest.Options{})
	if _, err := m.ReplayNative(t, failure); err == nil || !strings.Contains(err.Error(), "overlay") {
		t.Error(err)
	}
}
func nativeBoom()    { panic("boom") }
func differentBoom() { panic("different: panic: boom") }

func TestNativeCasePanic(t *testing.T) {
	for _, replace := range []bool{false, true} {
		cfg := schedtest.ModelConfig{}
		if replace {
			cfg.Replace = map[string]string{"modeltest.nativeBoom": "differentBoom"}
		}
		m, err := schedtest.CompileCaseWithConfig(cfg, replace, func(s *schedtest.Scenario, replace bool) {
			s.Go("actor", func(*schedtest.Actor) {
				if replace {
					nativeBoom()
				}
				z := 0
				_ = 1 / z
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		replay, err := m.ReplayNative(t, failure)
		if err != nil || replay.Reproduced == replace {
			t.Error(replace, failure, replay.Native, err)
		}
	}
}

func TestNativeDeferredPanic(t *testing.T) {
	for i := range 3 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			s.Go("actor", func(*schedtest.Actor) {
				defer func() { _ = i }()
				switch i {
				case 0:
					panic("boom")
				case 1:
					z := 0
					_ = 1 / z
				default:
					panic(errors.New("boom"))
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		result, err := m.ReplayNative(t, failure)
		if err != nil || !result.Reproduced {
			t.Error(i, err, failure)
		}
	}
}

type panicReason string
type panicNumber[T any] int

func namedBoom()  { panic(panicReason("boom")) }
func plainBoom()  { panic("boom") }
func stringBoom() { panic(panicNumber[string](42)) }
func reasonBoom() { panic(panicNumber[panicReason](42)) }

func TestNativeNamedPanic(t *testing.T) {
	for i := range 6 {
		cfg := schedtest.ModelConfig{}
		if i == 3 {
			cfg.Replace = map[string]string{"modeltest.plainBoom": "namedBoom"}
		} else if i == 5 {
			cfg.Replace = map[string]string{"modeltest.stringBoom": "reasonBoom"}
		}
		m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
			s.Go("panic", func(*schedtest.Actor) {
				switch i {
				case 0:
					namedBoom()
				case 1:
					var value any = panicReason("boom")
					panic(value)
				case 2:
					defer namedBoom()
				case 4:
					reasonBoom()
				case 5:
					stringBoom()
				default:
					plainBoom()
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, failure)
		if err != nil || r.Reproduced != (i != 3 && i != 5) {
			t.Errorf("case %d: reproduced %t, %v", i, r.Reproduced, err)
		}
	}
}

type panicCode int

func (panicCode) Error() string { return "failure" }
func codeOne()                  { panic(panicCode(1)) }
func codeTwo()                  { panic(panicCode(2)) }

func TestNativeErrorPanic(t *testing.T) {
	for i := range 5 {
		cfg := schedtest.ModelConfig{}
		if i == 4 {
			cfg.Replace = map[string]string{"modeltest.codeOne": "codeTwo"}
		}
		m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
			s.Go("panic", func(*schedtest.Actor) {
				switch i {
				case 0:
					panic(syscall.EPERM)
				case 1:
					var x error = panicCode(1)
					panic(x)
				case 2:
					defer codeOne()
				case 3:
					defer func() { panic(syscall.EPERM) }()
				default:
					codeOne()
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, f)
		if err != nil || r.Reproduced != (i != 4) {
			t.Errorf("case %d: reproduced %t, %v", i, r.Reproduced, err)
		}
	}
}

type panicPair[T any] struct{ Data [2]T }

func pairOne() { panic(panicPair[string]{[2]string{"a", "b"}}) }
func pairTwo() { panic(panicPair[string]{[2]string{"a", "c"}}) }
func TestNativeAggregatePanic(t *testing.T) {
	for i := range 6 {
		cfg := schedtest.ModelConfig{}
		if i == 4 {
			cfg.Replace = map[string]string{"modeltest.pairOne": "pairTwo"}
		}
		m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
			s.Go("panic", func(*schedtest.Actor) {
				switch i {
				case 0:
					panic(struct{ N int }{1})
				case 1:
					var x any = [1]int{7}
					panic(x)
				case 2:
					defer pairOne()
				case 3:
					panic(struct {
						A [2]int
						B bool
					}{})
				case 5:
					panic(struct{ Ptr *int }{})
				default:
					pairOne()
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, f)
		if i == 5 {
			if err == nil || !strings.Contains(err.Error(), "cannot compare panic payload") {
				t.Errorf("want unsupported pointer field, got %v", err)
			}
			continue
		}
		if err != nil || r.Reproduced != (i != 4) {
			t.Errorf("case %d: reproduced %t, %v", i, r.Reproduced, err)
		}
	}
}

func localPanic() {
	type code int
	panic(code(42))
}

func otherLocalPanic() {
	type code int
	panic(code(42))
}

func TestNativeLocalPanic(t *testing.T) {
	cfg := schedtest.ModelConfig{Replace: map[string]string{"modeltest.localPanic": "otherLocalPanic"}}
	for i := range 4 {
		m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
			s.Go("panic", func(*schedtest.Actor) {
				type local int
				type alias = local
				switch i {
				case 1:
					panic([1]alias{42})
				case 2:
					panic(panicNumber[local](42))
				case 3:
					panic(panicNumber[*local](42))
				default:
					localPanic()
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		if _, err := m.ReplayNative(t, f); err == nil || !strings.Contains(err.Error(), "cannot compare panic payload") {
			t.Errorf("case %d: want unsupported local type, got %v", i, err)
		}
	}
}

// A phantom type argument identifies the type. Decoding the panic value
// must not follow the argument's fields back into the same instantiation.
type recursivePanic struct{ Tag panicNumber[recursivePanic] }

func TestNativePhantomPanic(t *testing.T) {
	for i := range 2 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			s.Go("actor", func(*schedtest.Actor) {
				if i == 0 {
					panic(panicNumber[*recursivePanic](42))
				}
				panic(recursivePanic{42})
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		replay, err := m.ReplayNative(t, failure)
		if err != nil || !replay.Reproduced {
			t.Fatalf("case %d: %+v, %v", i, replay, err)
		}
	}
}

func plainFailure()    { panic(errors.New("failure")) }
func wrappedFailure()  { panic(fmt.Errorf("%w", errors.New("failure"))) }
func joinedFailure()   { panic(errors.Join(errors.New("failure"))) }
func deadlineFailure() { panic(context.DeadlineExceeded) }
func deadlineMessage() { panic(errors.New("context deadline exceeded")) }

func builtinErrorChanges() [][2]string {
	return [][2]string{
		{"codeOne", "plainFailure"},
		{"plainFailure", "codeOne"},
		{"wrappedFailure", "plainFailure"},
		{"plainFailure", "wrappedFailure"},
		{"joinedFailure", "wrappedFailure"},
		{"deadlineFailure", "deadlineMessage"},
		{}, {}, {}, {}, {},
	}
}

func TestNativeBuiltinErrorPanic(t *testing.T) {
	for i, change := range builtinErrorChanges() {
		cfg := schedtest.ModelConfig{}
		if change[0] != "" {
			cfg.Replace = map[string]string{"modeltest." + change[0]: change[1]}
		}
		m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
			s.Go("actor", func(*schedtest.Actor) {
				switch i {
				case 0:
					codeOne()
				case 1, 3:
					plainFailure()
				case 2, 6:
					wrappedFailure()
				case 4, 7:
					defer joinedFailure()
				case 5, 8:
					deadlineFailure()
				case 9:
					panic(os.ErrDeadlineExceeded)
				case 10:
					panic(context.Canceled)
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		replay, err := m.ReplayNative(t, failure)
		if err != nil || replay.Reproduced != (change[0] == "") {
			t.Errorf("case %d: reproduced %t, %v", i, replay.Reproduced, err)
		}
	}
}

type imitationRuntimeError int

func (imitationRuntimeError) RuntimeError() {}
func (imitationRuntimeError) Error() string { return "runtime error: integer divide by zero" }
func pretendDivision(pointer bool) {
	var x imitationRuntimeError
	if pointer {
		panic(&x)
	}
	panic(x)
}
func nativeDivision(bool) { var z int; _ = 1 / z }

func TestNativeRuntimePanic(t *testing.T) {
	cfg := schedtest.ModelConfig{Replace: map[string]string{"modeltest.pretendDivision": "nativeDivision"}}
	for _, pointer := range []bool{false, true} {
		m, err := schedtest.CompileCaseWithConfig(cfg, pointer, func(s *schedtest.Scenario, pointer bool) {
			s.Go("panic", func(*schedtest.Actor) { pretendDivision(pointer) })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, f)
		if err != nil || r.Reproduced || r.Native == nil {
			t.Errorf("pointer %t: reproduced %t, %v", pointer, r.Reproduced, err)
		}
	}
}

func twiceWrappedFailure()  { panic(fmt.Errorf("%w", fmt.Errorf("%w", errors.New("failure")))) }
func joinedWrappedFailure() { panic(errors.Join(fmt.Errorf("%w", errors.New("failure")))) }
func wrappedOne()           { panic(fmt.Errorf("%w", panicCode(1))) }
func wrappedTwo()           { panic(fmt.Errorf("%w", panicCode(2))) }

func wrappedPanicChanges() [][2]string {
	return [][2]string{
		{"wrappedFailure", "twiceWrappedFailure"},
		{"twiceWrappedFailure", "wrappedFailure"},
		{"joinedFailure", "joinedWrappedFailure"},
		{"wrappedOne", "wrappedTwo"},
		{}, {}, {},
	}
}

func TestNativeWrappedPanic(t *testing.T) {
	for i, change := range wrappedPanicChanges() {
		cfg := schedtest.ModelConfig{}
		if change[0] != "" {
			cfg.Replace = map[string]string{"modeltest." + change[0]: change[1]}
		}
		m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
			s.Go("panic", func(*schedtest.Actor) {
				switch i {
				case 0:
					wrappedFailure()
				case 1, 4:
					defer twiceWrappedFailure()
				case 2:
					joinedFailure()
				case 3, 5:
					wrappedOne()
				case 6:
					joinedWrappedFailure()
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, f)
		if err != nil || r.Reproduced != (change[0] == "") {
			t.Errorf("case %d: reproduced %t, %v", i, r.Reproduced, err)
		}
	}
}

func panicEOF() error   { return io.EOF }
func panicFresh() error { return errors.New("EOF") }
func TestNativeSentinelPanic(t *testing.T) {
	for i := range 12 {
		cfg := schedtest.ModelConfig{}
		if i%4 == 0 {
			cfg.Replace = map[string]string{"modeltest.panicEOF": "panicFresh"}
		}
		if i%4 == 1 {
			cfg.Replace = map[string]string{"modeltest.panicFresh": "panicEOF"}
		}
		m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
			s.Go("actor", func(*schedtest.Actor) {
				var e error
				if i%2 == 0 {
					e = panicEOF()
				} else {
					e = panicFresh()
				}
				switch i / 4 {
				case 1:
					e = fmt.Errorf("read: %w", e)
				case 2:
					e = errors.Join(context.Canceled, e)
				}
				panic(e)
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, f)
		if err != nil || r.Reproduced != (i%4 >= 2) {
			t.Errorf("case %d: %+v, %v", i, r, err)
		}
	}
}

var nativePrivate = errors.New("private")

func TestNativeUnknownSentinel(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("actor", func(*schedtest.Actor) { panic(nativePrivate) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, f := m.Explore(schedtest.Options{})
	r, err := m.ReplayNative(t, f)
	if err == nil || r.Reproduced || !strings.Contains(err.Error(), "identity") {
		t.Fatalf("%+v, %v", r, err)
	}
}

func panicPrivate() error {
	load := func() error { return nativePrivate }
	return load()
}

func privateFresh() error { return errors.New("private") }
func otherFresh() error   { return errors.New("private") }

func TestNativePrivateSentinel(t *testing.T) {
	for i := range 6 {
		cfg := schedtest.ModelConfig{Replace: map[string]string{"modeltest.panicPrivate": "privateFresh"}}
		if i%2 == 1 {
			cfg.Replace = map[string]string{"modeltest.privateFresh": "panicPrivate"}
		}
		m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
			s.Go("actor", func(*schedtest.Actor) {
				var e error
				if i%2 == 0 {
					e = panicPrivate()
				} else {
					e = privateFresh()
				}
				switch i / 2 {
				case 1:
					e = fmt.Errorf("read: %w", e)
				case 2:
					e = errors.Join(e, io.EOF)
				}
				panic(e)
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		if r, err := m.ReplayNative(t, f); err == nil || r.Reproduced || !strings.Contains(err.Error(), "identity") {
			t.Errorf("case %d: %+v, %v", i, r, err)
		}
	}

	cfg := schedtest.ModelConfig{Replace: map[string]string{"modeltest.otherFresh": "privateFresh"}}
	m, err := cfg.Compile(func(s *schedtest.Scenario) {
		s.Go("actor", func(*schedtest.Actor) { panic(otherFresh()) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, f := m.Explore(schedtest.Options{})
	if r, err := m.ReplayNative(t, f); err != nil || !r.Reproduced {
		t.Errorf("both fresh: %+v, %v", r, err)
	}
}

func TestNativeNilPanic(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("panic", func(*schedtest.Actor) {
			defer func() { panic(recover()) }()
			panic(nil)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(schedtest.Options{})
	replay, err := m.ReplayNative(t, failure)
	if err != nil || !replay.Reproduced {
		t.Fatal(failure, replay.Native, err)
	}
}

func TestNativeDiscard(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		out := io.Discard
		s.Go("write", func(a *schedtest.Actor) {
			if n, err := out.Write([]byte("ok")); n == 2 && err == nil {
				a.Fatal("written")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(schedtest.Options{})
	if r, err := m.ReplayNative(t, failure); err != nil || !r.Reproduced {
		t.Fatal(r.Native, err)
	}
}

func panicTypedNil() {
	type alias = runtime.PanicNilError
	panic((*alias)(nil))
}
func panicUntypedNil() { panic(nil) }

func replayBackground() context.Context { return context.Background() }
func replayTODO() context.Context       { return context.TODO() }

// Compare the payload through helpers, aliases and deferred calls. A
// replacement changes the value without changing the route, even for
// the two nil panics that have identical messages.
func panicIdentityChanges() []struct{ actual, replacement string } {
	return []struct{ actual, replacement string }{
		{"panicTypedNil", "panicUntypedNil"},
		{"panicUntypedNil", "panicTypedNil"},
		{"replayBackground", "replayTODO"},
		{"replayTODO", "replayBackground"},
	}
}

func TestNativePanicIdentity(t *testing.T) {
	for i, tc := range panicIdentityChanges() {
		for _, replace := range []bool{false, true} {
			var cfg schedtest.ModelConfig
			if replace {
				cfg.Replace = map[string]string{"modeltest." + tc.actual: tc.replacement}
			}
			m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
				s.Go("panic", func(*schedtest.Actor) {
					switch i {
					case 0:
						panicTypedNil()
					case 1:
						defer panicUntypedNil()
					case 2:
						panic(replayBackground())
					case 3:
						defer func() { panic(replayTODO()) }()
					}
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			_, failure := m.Explore(schedtest.Options{})
			if r, err := m.ReplayNative(t, failure); err != nil || r.Native == nil || r.Reproduced == replace {
				t.Errorf("%s replace=%t: reproduced=%t, %v", tc.actual, replace, r.Reproduced, err)
			}
		}
	}
}

func TestNativeDerivedContextPanic(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("panic", func(*schedtest.Actor) {
			ctx := context.WithValue(context.Background(), 1, 2)
			panic(ctx)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(schedtest.Options{})
	if r, err := m.ReplayNative(t, failure); err == nil || !strings.Contains(err.Error(), "cannot compare panic payload") || r.Native != nil {
		t.Errorf("reproduced=%t, %v", r.Reproduced, err)
	}
}
