package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// starter has a method that shares its name with the package initializer.
type starter struct{ skip bool }

// init assigns the globals only when skip is unset.
func (s starter) init() starter {
	if !s.skip {
		methodSet, methodHook = 5, fastHook
	}
	return s
}

var (
	_ = starter{skip: true}.init()

	methodSet  int
	methodHook func() int
	literalSet func() int
)

func init() {
	_ = func() { literalSet = fastHook }
}

// TestInitLookalikes checks that the model does not take a method named init
// or a function literal that an init function never calls for package
// initialization. It cannot tell that neither runs, so it rejects the
// globals they assign.
func TestInitLookalikes(t *testing.T) {
	if methodSet != 0 || methodHook != nil || literalSet != nil {
		t.Fatal("initialization ran a lookalike")
	}
	for name, setup := range map[string]func(*schedtest.Scenario){
		"methodSet": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) { _ = methodSet })
		},
		"methodHook": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) { _ = methodHook })
		},
		"literalSet": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) { _ = literalSet })
		},
	} {
		_, err := schedtest.Compile(setup)
		if err == nil || !strings.Contains(err.Error(), "modeltest."+name) {
			t.Errorf("%s: want a rejection, got %v", name, err)
		}
	}
}

var (
	enableHook                  bool
	andHook, orHook, alwaysHook func() int
	_                           = enableHook && setAndHook(fastHook)
	_                           = !enableHook || setOrHook(fastHook)
	_                           = setAlwaysHook(fastHook)
)

func setAndHook(f func() int) bool    { andHook = f; return true }
func setOrHook(f func() int) bool     { orHook = f; return true }
func setAlwaysHook(f func() int) bool { alwaysHook = f; return true }

func TestConditionalSetter(t *testing.T) {
	if andHook != nil || orHook != nil || alwaysHook() != 2 {
		t.Fatal("unexpected hook initialization")
	}
	rejectHook(t, "modeltest.andHook", func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) { _ = andHook })
	})
	rejectHook(t, "modeltest.orHook", func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) { _ = orHook })
	})
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if alwaysHook() != 2 {
				panic("wrong hook")
			}
		})
	}, schedtest.Options{})
}

var nestedSetterHook func() int

func innerSetter(f func() int) { nestedSetterHook = f }

func outerSetter(f func() int) {
	nestedSetterHook = f
	innerSetter(fastHook)
}

func init() { outerSetter(defaultHook) }

func TestNestedSetter(t *testing.T) {
	if nestedSetterHook() != 2 {
		t.Fatal("inner setter did not run")
	}
	rejectHook(t, "modeltest.nestedSetterHook", func(s *schedtest.Scenario) {
		s.Go("hook", func(*schedtest.Actor) {
			if nestedSetterHook() != 2 {
				panic("stale hook")
			}
		})
	})
}
