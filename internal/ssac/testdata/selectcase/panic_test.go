package selectcase

import (
	"errors"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func TestPanicHelpers(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, n := range []int{0, 2} {
			m, err := st.CompileCase(n, func(s *st.Scenario, n int) {
				s.Go("run", func(a *st.Actor) {
					if 2%n == 0 {
						a.Step("before")
						latePanic()
					}
				})
			})
			if err != nil {
				t.Fatal(n, err)
			}
			_, err = m.Explore(st.Options{})
			var f *st.Failure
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
		m, err := st.Compile(func(s *st.Scenario) {
			s.Go("defer", func(*st.Actor) { defer latePanic() })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(st.Options{})
		var f *st.Failure
		if !errors.As(err, &f) || !strings.HasSuffix(f.Cause.Error(), "latePanic: panic: 3") {
			t.Fatal(err)
		}
	})
}
