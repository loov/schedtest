package boundary_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func nilArgument(s *schedtest.Scenario) {
	s.Go("panic", func(*schedtest.Actor) { panic(nil) })
}

// The parent and child can have different runtime settings. Search
// can also follow a later change without recompiling the scenario.
func TestPanicNilSetting(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		t.Setenv("GODEBUG", "panicnil=0")
		m, err := schedtest.Compile(nilArgument)
		if err != nil {
			t.Fatal(err)
		}
		checkPanic := func() error {
			t.Helper()
			_, err := m.Explore(schedtest.Options{})
			if f, ok := errors.AsType[*schedtest.Failure](err); !ok || !strings.Contains(f.Cause.Error(), "panic called with nil argument") {
				t.Fatal(err)
			}
			return err
		}
		failure := checkPanic()
		t.Setenv("GODEBUG", "panicnil=1")
		check := func(err error) {
			t.Helper()
			if err == nil || !strings.Contains(err.Error(), "panicnil=1") {
				t.Errorf("want panicnil diagnostic, got %v", err)
			}
		}
		_, err = schedtest.Compile(nilArgument)
		check(err)
		_, err = schedtest.CompileCase(2, variable)
		check(err)
		_, err = m.Explore(schedtest.Options{})
		check(err)
		_, err = m.ReplayNative(t, failure)
		check(err)
		t.Setenv("GODEBUG", "panicnil=1,panicnil=0")
		checkPanic()
		if r, err := m.ReplayNative(t, failure); err != nil || !r.Reproduced {
			t.Fatal(r, err)
		}
	})
}
