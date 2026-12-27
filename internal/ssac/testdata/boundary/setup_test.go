package boundary_test

import (
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func offset(x uint8) int { return int(x+1) & 3 }

func calculated(s *st.Scenario, n int) {
	start := uint8(n)
	width := offset(start)
	for range 3 {
		width = width*2 + 1
	}
	choices := width%7 + 1
	check := -n <= 0
	s.Go("pick", func(a *st.Actor) {
		if !check {
			panic("bad sign")
		}
		a.Choose("pick", choices)
	})
}

func TestCaseSetupValues(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, n := range []int{0, 1, 2, 3, 255, 257} {
			want := (offset(uint8(n))*8+7)%7 + 1
			got := st.CheckCase(t, n, calculated, st.Options{Compact: true, Audit: true})
			if got.Runs != want || !got.Complete {
				t.Fatal(n, want, got)
			}
		}
		_, err := st.CompileCase(1, func(s *st.Scenario, n int) {
			width := 9 / n
			s.Go("dynamic divisor", func(a *st.Actor) { a.Choose("n", width) })
		})
		if err == nil || !strings.Contains(err.Error(), "setup_test.go:") {
			t.Fatal(err)
		}
	})
}
