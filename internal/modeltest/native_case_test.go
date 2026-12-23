package modeltest

import (
	"errors"
	"os"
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
