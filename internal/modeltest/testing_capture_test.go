package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

func sameTest[T comparable](a, b T) bool { return a == b }

func TestTestingCaptures(t *testing.T) {
	alias := t
	var optional *testing.T
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("check", func(*schedtest.Actor) {
			if t != alias || !sameTest(t, alias) || &t == &alias {
				panic("aliased handles have separate variables")
			}
			if optional != nil {
				panic("optional handle set")
			}
		})
	}, schedtest.Options{})
}

func TestAmbiguousTestingCapture(t *testing.T) {
	alias := t
	if testing.Short() {
		alias = nil
	}
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("check", func(*schedtest.Actor) {
			if alias == nil {
				panic("nil")
			}
		})
	})
	if err == nil || !strings.Contains(err.Error(), "captured") {
		t.Fatalf("want ambiguous captured variable, got %v", err)
	}
}

func TestTestingCaptureReassigned(t *testing.T) {
	alias := t
	change := func() { alias = nil }
	change()
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("check", func(*schedtest.Actor) {
			if alias == nil {
				panic("nil")
			}
		})
	})
	if err == nil || !strings.Contains(err.Error(), "captured") {
		t.Fatalf("want reassigned capture error, got %v", err)
	}
}

func setupWithHandle(t *testing.T) func(*schedtest.Scenario) {
	return func(s *schedtest.Scenario) {
		s.Go("check", func(*schedtest.Actor) { t.Helper() })
	}
}

func TestTestingCaptureHelper(t *testing.T) {
	schedtest.Check(t, setupWithHandle(t), schedtest.Options{})
}

func TestTestingCaptureBeforeStore(t *testing.T) {
	var alias *testing.T
	copyOfAlias := alias
	alias = t
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("check", func(*schedtest.Actor) {
			if alias == copyOfAlias {
				panic("equal")
			}
		})
	})
	if err == nil || !strings.Contains(err.Error(), "captured") {
		t.Fatalf("want ambiguous captured variable, got %v", err)
	}
}

func nilHandleSetup(t *testing.T) func(*schedtest.Scenario) {
	return func(s *schedtest.Scenario) {
		s.Go("check", func(*schedtest.Actor) {
			defer func() {
				if recover() == nil {
					panic("nil receiver did not panic")
				}
			}()
			t.Helper()
		})
	}
}

func mixedHandleSetup(t *testing.T) func(*schedtest.Scenario) {
	return func(s *schedtest.Scenario) {
		s.Go("check", func(*schedtest.Actor) { t.Helper() })
	}
}

func TestTestingCaptureNilHelper(t *testing.T) {
	var alias *testing.T
	schedtest.Both(t, nilHandleSetup(alias))
	for _, setup := range []func(*schedtest.Scenario){mixedHandleSetup(nil), mixedHandleSetup(t)} {
		_, err := schedtest.Compile(setup)
		if err == nil || !strings.Contains(err.Error(), "captured") {
			t.Fatalf("want ambiguous captured variable, got %v", err)
		}
	}
}

func TestTestingCaptureSubtest(t *testing.T) {
	key := 42
	t.Run("helper", func(t *testing.T) {
		if key != 42 {
			t.Fatal(key)
		}
		schedtest.Check(t, func(s *schedtest.Scenario) {
			s.Go("check", func(*schedtest.Actor) { t.Helper() })
		}, schedtest.Options{})
	})
}

type captureSuite struct{}

// A Test prefix on a method does not mean testing supplied its arguments.
func (captureSuite) TestSetup(t *testing.T) func(*schedtest.Scenario) {
	return func(s *schedtest.Scenario) {
		s.Go("check", func(*schedtest.Actor) {
			if t != nil {
				panic("unexpected testing handle")
			}
		})
	}
}

func TestTestingCaptureMethod(t *testing.T) {
	suite := captureSuite{}
	setup := suite.TestSetup(nil)
	native.Check(t, setup, schedtest.Options{})
	method := suite.TestSetup
	for _, f := range []func(*schedtest.Scenario){setup, method(t)} {
		if _, err := schedtest.Compile(f); err == nil || !strings.Contains(err.Error(), "captured testing handle") {
			t.Fatalf("want ambiguous captured testing handle, got %v", err)
		}
	}
}

// A function the testing driver runs can also receive an explicit nil.
// The setup has the same source position on both calls.
func TestTestingCaptureDirect(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("check", func(*schedtest.Actor) {
			if t == nil {
				panic("missing handle")
			}
		})
	})
	if err == nil || !strings.Contains(err.Error(), "captured testing handle") {
		panic("accepted an ambiguous testing parameter")
	}
}

func TestTestingCaptureAlias(t *testing.T) {
	alias := t
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("check", func(*schedtest.Actor) { alias.Helper() })
	})
	if err == nil || !strings.Contains(err.Error(), "captured testing handle") {
		panic("accepted an ambiguous testing alias")
	}
}

func TestTestingCaptureCallers(t *testing.T) {
	TestTestingCaptureDirect(nil)
	alias := TestTestingCaptureAlias
	func() { alias(nil) }()
	// A second caller supplying another real handle is fine.
	TestTestingCaptures(t)
	t.Run("driver", TestTestingCaptures)
}
