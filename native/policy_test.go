package native

import (
	"slices"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

// twoWriters gives each of two actors two writes so schedules can differ in
// preemption count.
func twoWriters() search.Machine[[2]int] {
	return search.Machine[[2]int]{Actors: 2,
		Offer: func(s [2]int, i int) (string, int) {
			if s[i] < 2 {
				return "write", 1
			}
			return "", 0
		},
		Resume: func(s [2]int, c Choice) [2]int { s[c.Actor]++; return s }}
}

// TestBound checks that a zero preemption budget lets either writer finish
// first without interruption.
func TestBound(t *testing.T) {
	for _, native := range []bool{false, true} {
		var paths []string
		o := Options{Exhaustive: true, Trace: func(p []Choice) { paths = append(paths, Schedule(p)) }}
		o.PreemptionBound = new(0)
		var stats Stats
		if native {
			stats = Search(t, forScenario(func(s *Scenario) { s.Group("worker", 2, func(a *Actor) { a.Step("write") }) }), o)
		} else {
			stats = twoWriters().Search(t, o)
		}
		if !stats.BoundComplete || stats.Complete || !slices.Equal(paths, []string{"0,0,1,1", "1,1,0,0"}) {
			t.Fatal(stats, paths)
		}
	}
}

func TestSeedOrdersVariants(t *testing.T) {
	m := search.Machine[int]{
		Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s == 0 {
				return "pick", 3
			}
			return "", 0
		},
		Resume: func(s int, c Choice) int { return c.Variant + 1 },
	}
	for _, native := range []bool{false, true} {
		var seen [3]bool
		for seed := int64(1); seed <= 32; seed++ {
			opts := Options{Seed: seed, Coverage: true, MaxRuns: 1, Trace: func(p []Choice) {
				seen[p[len(p)-1].Variant] = true
			}}
			if native {
				Search(t, forScenario(func(s *Scenario) { s.Go("actor", func(a *Actor) { a.Choose("pick", 3) }) }), opts)
			} else {
				m.Search(t, opts)
			}
		}
		if seen != [3]bool{true, true, true} {
			t.Fatal(native, seen)
		}
	}
}

// TestSeedOrdersDepth checks that a seed shuffles each step of one path
// independently. Few seeds should run one actor to completion first.
func TestSeedOrdersDepth(t *testing.T) {
	const steps, seeds = 10, 400
	m := search.Machine[[2]int]{Actors: 2,
		Offer: func(s [2]int, i int) (string, int) {
			if s[i] < steps {
				return "step", 1
			}
			return "", 0
		},
		Resume: func(s [2]int, c Choice) [2]int { s[c.Actor]++; return s }}
	native := func(s *Scenario) {
		s.Group("actor", 2, func(a *Actor) {
			for range steps - 1 {
				a.Step("step")
			}
		})
	}
	for _, runner := range []struct {
		name string
		run  func(Options) (Stats, error)
	}{
		{"value", m.Explore},
		{"native", func(o Options) (Stats, error) { return Explore(t, native, o) }},
	} {
		var first, unbroken [2]int
		for seed := int64(1); seed <= seeds; seed++ {
			trace := func(p []Choice) {
				n := 1
				for n < len(p) && p[n].Actor == p[0].Actor {
					n++
				}
				first[p[0].Actor]++
				if n >= steps {
					unbroken[p[0].Actor]++
				}
			}
			if _, err := runner.run(Options{Seed: seed, MaxRuns: 1, Trace: trace}); err != nil {
				t.Fatal(err)
			}
		}
		if min(first[0], first[1]) < seeds/4 {
			t.Errorf("%s: first steps by actor %v", runner.name, first)
		}
		// Independent orders give about one unbroken run in 512 seeds.
		if unbroken[0]+unbroken[1] > seeds/50 {
			t.Errorf("%s: %v of %d seeds ran one actor to completion first", runner.name, unbroken, seeds)
		}
	}
}

func TestCoverageReplayOrder(t *testing.T) {
	opts := Options{Coverage: true, Seed: 7}
	raw := make([]search.Alternative, 33)
	for i := range raw {
		raw[i] = search.Alternative{Choice: Choice{Actor: i, Label: "step"}, Count: search.MaxSpread}
	}
	raw[32] = search.Alternative{Choice: Choice{Actor: -1, Delay: 1}, Count: 1}
	prior := search.Variants(opts, raw)
	search.Order(opts, prior, 0, nil)
	x := explorer{opts: opts, path: []decision{{choices: prior}}}
	if got := x.bounded(slices.Clone(raw), 0, 1); !slices.Equal(got, prior) {
		t.Fatal("lost order")
	}
	raw[30].Choice.Label = "other"
	if got := x.bounded(slices.Clone(raw), 0, 1); slices.Equal(got, prior) {
		t.Fatal("lost changed label")
	}
}

func BenchmarkCoverageReplay(b *testing.B) {
	opts := Options{Coverage: true, Seed: 1}
	raw := make([]search.Alternative, 128)
	for i := range raw {
		raw[i] = search.Alternative{Choice: Choice{Actor: i}, Count: search.MaxSpread}
	}
	prior := search.Variants(opts, raw)
	search.Order(opts, prior, 0, nil)
	x := explorer{opts: opts, path: []decision{{choices: prior}}}
	for b.Loop() {
		x.bounded(raw, 0, 1)
	}
}
