package selectcase

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestPanicHelpers(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, n := range []int{0, 2} {
			m, err := schedtest.CompileCase(n, func(s *schedtest.Scenario, n int) {
				s.Go("run", func(a *schedtest.Actor) {
					if 2%n == 0 {
						a.Step("before")
						latePanic()
					}
				})
			})
			if err != nil {
				t.Fatal(n, err)
			}
			_, err = m.Explore(schedtest.Options{})
			var f *schedtest.Failure
			if !errors.As(err, &f) {
				t.Fatal(n, err)
			}
			want := "latePanic: panic: 3"
			if n == 0 {
				want = "runtime error: integer divide by zero"
			}
			if !strings.HasSuffix(f.Cause.Error(), want) {
				t.Fatal(n, f)
			}
		}
		m, err := schedtest.Compile(func(s *schedtest.Scenario) {
			s.Go("defer", func(*schedtest.Actor) { defer latePanic() })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		var f *schedtest.Failure
		if !errors.As(err, &f) || !strings.HasSuffix(f.Cause.Error(), "latePanic: panic: 3") {
			t.Fatal(err)
		}
	})
}
