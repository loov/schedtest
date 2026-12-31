package boundary

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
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
	schedtest.Run(t, func(t *testing.T) {
		for _, setup := range []func(*schedtest.Scenario){
			func(s *schedtest.Scenario) {
				s.Go("code", func(a *schedtest.Actor) {
					a.Step("ready")
					panicWithCode()
				})
			},
			func(s *schedtest.Scenario) {
				s.Go("nil", func(*schedtest.Actor) { panicNilError() })
			},
			func(s *schedtest.Scenario) {
				s.Go("flag", func(*schedtest.Actor) { panic(false) })
			},
			func(s *schedtest.Scenario) {
				s.Go("large", func(*schedtest.Actor) { panic(uint64(1<<64 - 1)) })
			},
			func(s *schedtest.Scenario) {
				s.Go("empty", func(*schedtest.Actor) { panic("") })
			},
		} {
			m, err := schedtest.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			_, failure := m.Explore(schedtest.Options{Storage: func(schedtest.StorageStats) {}})
			f, ok := errors.AsType[*schedtest.Failure](failure)
			if !ok {
				t.Fatal(failure)
			}
			r, err := m.ReplayNative(t, f)
			if err != nil || !r.Reproduced || r.Reference == nil || r.Native == nil || r.Schedule != schedtest.Schedule(f.Path) {
				t.Fatal(err, r, failure)
			}
			wrong := &schedtest.Failure{Path: f.Path, Cause: schedtest.Violation(f.Cause.Error())}
			if r, err := m.ReplayNative(t, wrong); err == nil || r.Native != nil || r.Reproduced {
				t.Fatal("matched violation with panic text", r, err)
			}
		}
	})
}

func TestCaseNativePanicProjection(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, setup := range []func(*schedtest.Scenario){
			func(s *schedtest.Scenario) {
				s.Go("pick", func(a *schedtest.Actor) { panic(a.Choose("pick", 2)) })
			},
			func(s *schedtest.Scenario) {
				s.Go("nil", func(*schedtest.Actor) { panic(nil) })
				s.Go("text", func(*schedtest.Actor) { panic("panic called with nil argument") })
			},
			func(s *schedtest.Scenario) {
				s.Go("divide", func(a *schedtest.Actor) {
					_ = 1 / a.Choose("pick", 2)
					panic(nil)
				})
			},
			func(s *schedtest.Scenario) {
				s.Go("first", func(*schedtest.Actor) { panic(1) })
				s.Go("second", func(*schedtest.Actor) { panic("1") })
			},
			func(s *schedtest.Scenario) {
				s.Go("mixed", func(a *schedtest.Actor) {
					_ = 1 / a.Choose("pick", 2)
					panic("runtime error: integer divide by zero")
				})
			},
			func(s *schedtest.Scenario) {
				s.Go("index", func(a *schedtest.Actor) {
					var data [2]int
					_ = data[a.Choose("pick", 3)]
					panic("index out of range")
				})
			},
			func(s *schedtest.Scenario) {
				s.Go("generic", func(*schedtest.Actor) { panic(panicNumber[string](3)) })
			},
		} {
			m, err := schedtest.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			_, failure := m.Explore(schedtest.Options{})
			f, ok := errors.AsType[*schedtest.Failure](failure)
			if !ok {
				t.Fatal(failure)
			}
			r, err := m.ReplayNative(t, failure)
			if err != nil || r.Native == nil || !r.Reproduced || r.Reference == nil {
				t.Fatal(failure, err, r)
			}
			// The same text without the modeled type must never be
			// enough to authorize running a native actor.
			forged := &schedtest.Failure{Path: f.Path, Cause: schedtest.Fault(f.Cause.Error())}
			if r, err := m.ReplayNative(t, forged); err == nil || r.Native != nil || r.Schedule != "" {
				t.Fatal(err, r)
			}
		}
	})
}

// A local type can shadow a package type with the same spelling. Its
// identity is unavailable to the full-copy projection.
func TestCaseNativeLocalPanic(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(func(s *schedtest.Scenario) {
			s.Go("local", func(*schedtest.Actor) {
				type panicTypeSSA int8
				panic(panicTypeSSA(-3))
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, failure)
		if err == nil || r.Reference == nil || r.Native != nil || r.Reproduced || r.Schedule != "" {
			t.Fatal(failure, err, r)
		}
	})
}
