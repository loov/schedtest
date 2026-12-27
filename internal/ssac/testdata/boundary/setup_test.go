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

type config struct {
	N      int
	Switch bool
	Slots  [2]int
}

func configure(s *st.Scenario, in *config) {
	alias := in
	width := in.N
	if in.Switch && width < 4 {
		width = offset(uint8(width)) + 1
		alias.Slots[0] = width
		in.Slots[1] = alias.Slots[0]
		alias.Slots[0]++
	} else if width == 4 {
		width = 2
		in.Slots[1] = 2
	}
	// Capture the original width before a second conditional write.
	previous := in.Slots[0]
	if width == 2 || in.Switch {
		alias.Slots[0] = width
	}
	count := width + in.Slots[1] + previous + alias.Slots[0]
	s.Go("pick", func(a *st.Actor) { a.Choose("pick", count) })
}

func TestCaseSetupBranches(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, on := range []bool{false, true} {
			for n := 1; n <= 5; n++ {
				in := config{N: n, Switch: on, Slots: [2]int{3, 5}}
				width, x, y := n, 3, 5
				if on && n < 4 {
					width = offset(uint8(n)) + 1
					x, y = width+1, width
				} else if n == 4 {
					width, y = 2, 2
				}
				before := x
				if width == 2 || on {
					x = width
				}
				got := st.CheckCase(t, &in, configure, st.Options{Compact: true, Audit: true})
				if !got.Complete || got.Runs != width+y+before+x || in.Slots != [2]int{3, 5} {
					t.Fatal(in, got, width+y+before+x)
				}
			}
		}
	})
}

func TestCaseSetupRefusals(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, setup := range []func(*st.Scenario, int){
			func(s *st.Scenario, n int) {
				if n > 0 {
					s.Go("extra", func(*st.Actor) {})
				}
				s.Go("always", func(*st.Actor) {})
			},
			func(s *st.Scenario, n int) {
				x := 1
				for i := 0; i < n; i++ {
					x++
				}
				s.Go("pick", func(a *st.Actor) { a.Choose("pick", x) })
			},
			func(s *st.Scenario, n int) {
				p := new(int)
				if n > 0 {
					p = new(int)
				}
				s.Go("write", func(*st.Actor) { *p++ })
			},
		} {
			if _, err := st.CompileCase(0, setup); err == nil || !strings.Contains(err.Error(), "setup_test.go:") {
				t.Fatal(err)
			}
		}
	})
}

func TestCaseSetupLoop(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, n := range []int{0, 1, 2, 3} {
			stats := st.CheckCase(t, n, func(s *st.Scenario, n int) {
				width := 1
				for i := range 3 {
					if n > i {
						width = width*2 + offset(0)
					}
				}
				s.Go("step", func(a *st.Actor) { a.Choose("pick", width) })
			}, st.Options{})
			if want := 2<<n - 1; stats.Runs != want {
				t.Fatal(n, want, stats)
			}
		}
	})
}
