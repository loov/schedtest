package boundary

import (
	"errors"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

// Deliberately use the same name as the generated type alias.
type panicTypeSSA int8
type panicAlias = panicTypeSSA
type panicNumber[T any] int

func panicWithCode() { panic(panicAlias(-3)) }

func panicNilError() {
	type alias = error
	var err alias
	panic(err)
}

func TestCaseNativePanic(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, setup := range []func(*st.Scenario){
			func(s *st.Scenario) {
				s.Go("code", func(a *st.Actor) {
					a.Step("ready")
					panicWithCode()
				})
			},
			func(s *st.Scenario) {
				s.Go("nil", func(*st.Actor) { panicNilError() })
			},
			func(s *st.Scenario) {
				s.Go("flag", func(*st.Actor) { panic(false) })
			},
			func(s *st.Scenario) {
				s.Go("large", func(*st.Actor) { panic(uint64(1<<64 - 1)) })
			},
			func(s *st.Scenario) {
				s.Go("empty", func(*st.Actor) { panic("") })
			},
		} {
			m, err := st.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			_, failure := m.Explore(st.Options{Storage: func(st.StorageStats) {}})
			f, ok := errors.AsType[*st.Failure](failure)
			if !ok {
				t.Fatal(failure)
			}
			r, err := m.ReplayNative(t, f)
			if err != nil || !r.Reproduced || r.Reference == nil || r.Native == nil || r.Schedule != st.Schedule(f.Path) {
				t.Fatal(err, r, failure)
			}
			wrong := &st.Failure{Path: f.Path, Cause: st.Violation(f.Cause.Error())}
			if r, err := m.ReplayNative(t, wrong); err == nil || r.Native != nil || r.Reproduced {
				t.Fatal("matched violation with panic text", r, err)
			}
		}
	})
}

func TestCaseNativePanicLimits(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, setup := range []func(*st.Scenario){
			func(s *st.Scenario) {
				s.Go("pick", func(a *st.Actor) { panic(a.Choose("pick", 2)) })
			},
			func(s *st.Scenario) {
				s.Go("nil", func(*st.Actor) { panic(nil) })
				s.Go("text", func(*st.Actor) { panic("panic called with nil argument") })
			},
			func(s *st.Scenario) {
				s.Go("divide", func(a *st.Actor) {
					_ = 1 / a.Choose("pick", 2)
					panic(nil)
				})
			},
			func(s *st.Scenario) {
				s.Go("first", func(*st.Actor) { panic(1) })
				s.Go("second", func(*st.Actor) { panic("1") })
			},
			func(s *st.Scenario) {
				s.Go("mixed", func(a *st.Actor) {
					_ = 1 / a.Choose("pick", 2)
					panic("runtime error: integer divide by zero")
				})
			},
			func(s *st.Scenario) {
				s.Go("index", func(a *st.Actor) {
					var data [2]int
					_ = data[a.Choose("pick", 3)]
					panic("index out of range")
				})
			},
			func(s *st.Scenario) {
				s.Go("local", func(*st.Actor) {
					type panicTypeSSA int8
					panic(panicTypeSSA(-3))
				})
			},
			func(s *st.Scenario) {
				s.Go("generic", func(*st.Actor) { panic(panicNumber[string](3)) })
			},
		} {
			m, err := st.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			_, failure := m.Explore(st.Options{})
			if _, ok := errors.AsType[st.Fault](failure); !ok {
				t.Fatal(failure)
			}
			r, err := m.ReplayNative(t, failure)
			if err == nil || !strings.Contains(err.Error(), "native_panic_test.go:") || r.Native != nil || r.Reproduced || r.Schedule != "" {
				t.Fatal(err, r)
			}
		}
	})
}
