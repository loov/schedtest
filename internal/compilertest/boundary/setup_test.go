package boundary_test

import (
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

func offset(x uint8) int { return int(x+1) & 3 }

func calculated(s *schedtest.Scenario, n int) {
	start := uint8(n)
	width := offset(start)
	for range 3 {
		width = width*2 + 1
	}
	choices := width%7 + 1
	check := -n <= 0
	s.Go("pick", func(a *schedtest.Actor) {
		if !check {
			panic("bad sign")
		}
		a.Choose("pick", choices)
	})
}

func TestCaseSetupValues(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, n := range []int{0, 1, 2, 3, 255, 257} {
			want := (offset(uint8(n))*8+7)%7 + 1
			got := schedtest.CheckCase(t, n, calculated, schedtest.Options{Compact: true, Audit: true})
			if got.Runs != want || !got.Complete {
				t.Fatal(n, want, got)
			}
		}
	})
}

func TestCaseSetupDivision(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		divide := func(s *schedtest.Scenario, n int) {
			width := 9 / n
			s.Go("dynamic divisor", func(a *schedtest.Actor) { a.Choose("n", width) })
		}
		if got := schedtest.CheckCase(t, 1, divide, schedtest.Options{}); got.Runs != 9 || !got.Complete {
			t.Fatal(got)
		}
		if _, err := schedtest.CompileCase(0, divide); err == nil || !strings.Contains(err.Error(), "divide by zero") {
			t.Fatal(err)
		}
	})
}

type config struct {
	N      int
	Switch bool
	Slots  [2]int
}

func configure(s *schedtest.Scenario, in *config) {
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
	s.Go("pick", func(a *schedtest.Actor) { a.Choose("pick", count) })
}

func TestCaseSetupBranches(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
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
				got := schedtest.CheckCase(t, &in, configure, schedtest.Options{Compact: true, Audit: true})
				if !got.Complete || got.Runs != width+y+before+x || in.Slots != [2]int{3, 5} {
					t.Fatal(in, got, width+y+before+x)
				}
			}
		}
	})
}

func TestCaseDynamicSetup(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for i, setup := range []func(*schedtest.Scenario, int){
			func(s *schedtest.Scenario, n int) {
				if n > 0 {
					s.Go("extra", func(*schedtest.Actor) {})
				}
				s.Go("always", func(*schedtest.Actor) {})
			},
			func(s *schedtest.Scenario, n int) {
				x := 1
				for i := 0; i < n; i++ {
					x++
				}
				s.Go("pick", func(a *schedtest.Actor) { a.Choose("pick", x) })
			},
			func(s *schedtest.Scenario, n int) {
				p := new(int)
				if n > 0 {
					p = new(int)
				}
				s.Go("write", func(*schedtest.Actor) { *p++ })
			},
		} {
			for _, n := range []int{0, 2} {
				m, err := schedtest.CompileCase(n, setup)
				if err != nil {
					t.Fatal(err)
				}
				actors, runs := 1, 1
				if i == 0 && n > 0 {
					actors, runs = 2, 2
				}
				if i == 1 {
					runs += n
				}
				got, err := m.Explore(schedtest.Options{Exhaustive: true})
				if m.Actors != actors || err != nil || !got.Complete || got.Runs != runs {
					t.Fatal(i, n, m.Actors, got, err)
				}
			}
		}
	})
}

func TestCaseSetupLoop(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, n := range []int{0, 1, 2, 3} {
			stats := schedtest.CheckCase(t, n, func(s *schedtest.Scenario, n int) {
				width := 1
				for i := range 3 {
					if n > i {
						width = width*2 + offset(0)
					}
				}
				s.Go("step", func(a *schedtest.Actor) { a.Choose("pick", width) })
			}, schedtest.Options{})
			if want := 2<<n - 1; stats.Runs != want {
				t.Fatal(n, want, stats)
			}
		}
	})
}

func workers(s *schedtest.Scenario, n int) {
	s.Group("worker", n, func(a *schedtest.Actor) { a.Step("ready") })
}

func TestCaseSetupSize(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		var counts []int
		for n := 1; n <= 64; n++ {
			counts = append(counts, n)
		}
		// Reuse the compiled setup with a smaller group after the largest.
		for _, n := range append(counts, 2) {
			compile := schedtest.CompileCase[int]
			if n > 3 {
				// Check the initial offer without walking all 3^n states.
				compile = fixturetest.CompileCaseProbe[int]
			}
			m, err := compile(n, workers)
			if err != nil || m.Actors != n {
				t.Fatal(n, m.Actors, err)
			}
			if label, count := m.Offer(m.Initial, n-1); label != "worker["+strconv.Itoa(n-1)+"]" || count != 1 {
				t.Fatal(n, label, count)
			}
			if n <= 3 {
				// Each worker has three states. Exclude the initial combination.
				for _, opts := range []schedtest.Options{{Exhaustive: true}, {Compact: true, Audit: true}} {
					got, err := m.Explore(opts)
					if err != nil || !got.Complete || got.States != []int{2, 8, 26}[n-1] || opts.Exhaustive && got.Runs != []int{1, 6, 90}[n-1] {
						t.Fatal(n, got, err)
					}
				}
			}
		}
		for _, n := range []int{0, -1, 65, 1024, int(^uint(0) >> 1)} {
			if _, err := schedtest.CompileCase(n, workers); err == nil || !strings.Contains(err.Error(), "setup_test.go:") {
				t.Fatal(n, err)
			}
		}
	})
}

func TestCaseSetupGroupAfterActor(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, n := range []int{1, 2, 3} {
			m, err := schedtest.CompileCase(n, func(s *schedtest.Scenario, n int) {
				var mu sync.Mutex
				var done [4]bool
				s.Go("first", func(a *schedtest.Actor) { done[a.Index()] = true })
				count := n
				if n > 2 {
					count = 1
				}
				s.Group("work", count, func(a *schedtest.Actor) {
					mu.Lock()
					done[a.Index()] = true
					mu.Unlock()
				})
				s.Invariant(func() bool { return !done[3] })
			})
			if err != nil || m.Actors != []int{2, 3, 2}[n-1] {
				t.Fatal(n, m.Actors, err)
			}
			for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
				if stats, err := m.Explore(opts); err != nil || !stats.Complete {
					t.Fatal(n, stats, err)
				}
			}
		}
	})
}

func namedActors(s *schedtest.Scenario, name string) {
	s.Go(name, func(*schedtest.Actor) {})
	s.Group(name, 2, func(*schedtest.Actor) {})
}

func TestCaseActorNames(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		first, err := schedtest.CompileCase("first", namedActors)
		if err != nil {
			t.Fatal(err)
		}
		second, err := schedtest.CompileCase("", namedActors)
		if err != nil {
			t.Fatal(err)
		}
		for i, m := range []schedtest.Compiled{first, second} {
			for id, want := range [][]string{{"first", "first[0]", "first[1]"}, {"actor0", "[0]", "[1]"}}[i] {
				if label, n := m.Offer(m.Initial, id); label != want || n != 1 {
					t.Fatal(id, label, n, want)
				}
				if site := m.Site(m.Initial, id); !strings.Contains(site, want) {
					t.Fatal(site, want)
				}
			}
			m.Search(t, schedtest.Options{Compact: true, Audit: true})
		}
	})
}
