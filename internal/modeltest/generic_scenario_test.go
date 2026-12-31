package modeltest

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

type octet interface{ ~uint8 }

type genericOwner[T octet] struct{}

// countTo256 counts to 256 in T, which wraps to zero.
func countTo256[T octet]() T {
	var n T
	for range 256 {
		n++
	}
	return n
}

// here returns the position of the line after its caller's call.
func here() string {
	_, _, line, _ := runtime.Caller(1)
	return "generic_scenario_test.go:" + strconv.Itoa(line+1)
}

func refuseGeneric(t *testing.T, form, at string, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "type parameters") || !strings.Contains(err.Error(), at) {
		t.Errorf("%s: want a refusal at %s, got %v", form, at, err)
	}
}

func genericLiterals[T octet](t *testing.T) {
	at := here()
	setup := func(s *schedtest.Scenario) {
		s.Go("a", func(a *schedtest.Actor) {
			var n T
			for range 256 {
				n++
			}
			if n != 0 {
				a.Fatal("no wrap")
			}
		})
	}
	_, err := schedtest.Compile(setup)
	refuseGeneric(t, "Compile", at, err)
	_, err = schedtest.ModelConfig{Mode: schedtest.ModelReference}.Compile(setup)
	refuseGeneric(t, "ModelConfig.Compile", at, err)

	at = here()
	_, err = schedtest.CompileCase(3, func(s *schedtest.Scenario, x int) {
		s.Go("a", func(*schedtest.Actor) { _ = T(x) })
	})
	refuseGeneric(t, "CompileCase", at, err)

	step := func(s, in int) (int, int) { return s, in }
	at = here()
	_, err = schedtest.CompileLinear(0, step, func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
		s.Go("a", func(*schedtest.Actor) { id := h.Begin(1); h.End(id, int(countTo256[T]())) })
	})
	refuseGeneric(t, "CompileLinear", at, err)

	func() {
		at = here()
		_, err = schedtest.Compile(func(s *schedtest.Scenario) {
			s.Go("a", func(*schedtest.Actor) { _ = countTo256[T]() })
		})
		refuseGeneric(t, "nested literal", at, err)
	}()

	for range func(yield func() bool) { yield() } {
		at = here()
		_, err = schedtest.Compile(func(s *schedtest.Scenario) {
			s.Go("a", func(*schedtest.Actor) { _ = countTo256[T]() })
		})
		refuseGeneric(t, "range over func", at, err)
	}
}

func (genericOwner[T]) value(t *testing.T) {
	at := here()
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { _ = countTo256[T]() })
	})
	refuseGeneric(t, "value method", at, err)
}

func (*genericOwner[T]) pointer(t *testing.T) {
	at := here()
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { _ = countTo256[T]() })
	})
	refuseGeneric(t, "pointer method", at, err)
}

func genericMaker[T octet]() func(*schedtest.Scenario) {
	return func(s *schedtest.Scenario) {
		s.Go("a", func(*schedtest.Actor) { _ = countTo256[T]() })
	}
}

// TestGenericEnclosing checks that a scenario literal is refused where the
// compiler cannot see the type arguments. Its body would run with the
// type parameters in place, so a uint8 would not wrap.
func TestGenericEnclosing(t *testing.T) {
	genericLiterals[uint8](t)
	genericOwner[uint8]{}.value(t)
	new(genericOwner[uint8]).pointer(t)
	_, err := schedtest.Compile(genericMaker[uint8]())
	refuseGeneric(t, "returned literal", "generic_scenario_test.go:", err)
}

type genericCell[T octet] struct{ n T }

func (c *genericCell[T]) fill() T {
	c.n = 255
	c.n++
	return c.n
}

// The method and receiver have independent type arguments.
func (c *genericCell[T]) add[U ~int16 | ~int](delta U) T {
	c.n += T(delta)
	return c.n
}

func genericActor[T octet](s *schedtest.Scenario) {
	type local struct{ n T }
	s.Go("helper", func(a *schedtest.Actor) {
		var x local
		for range 256 {
			x.n++
		}
		if x.n != 0 {
			a.Fatal("no wrap in the helper")
		}
	})
}

// TestGenericHelpers checks that a scenario in an ordinary function can
// still use generic code with type arguments, also when the literal passes
// through a generic function.
func TestGenericHelpers(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		genericActor[uint8](s)
		s.Go("a", func(a *schedtest.Actor) {
			var c genericCell[uint8]
			fill, other := c.fill, (*genericCell[uint8]).fill
			if countTo256[uint8]() != 0 || fill() != 0 || other(&c) != 0 {
				a.Fatal("no wrap")
			}
			add := c.add[int16]
			if add(-1) != 255 || c.add(1) != 0 {
				a.Fatal("wrong generic method result")
			}
		})
	})
	m, err := schedtest.CompileCase(7, passSetup(func(s *schedtest.Scenario, x int) {
		s.Go("a", func(a *schedtest.Actor) {
			if x != 7 {
				a.Fatal("wrong input")
			}
		})
	}))
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

func passSetup[T any](setup func(*schedtest.Scenario, T)) func(*schedtest.Scenario, T) {
	return setup
}
