package search

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// faultyMachine derives the callbacks of p and the options of a search from
// the seed. Every callback can fail in several states, so a path can have
// more than one reason to fail and the first one has to win.
func faultyMachine(p *randomProgram, seed uint64) (Machine[randomState], Options) {
	m := p.machine()
	reached, terminal, order := reach(m)
	rng := rand.New(rand.NewPCG(seed, 3))
	if !reached[m.Initial] {
		order = append(order, m.Initial)
	}
	var ends []randomState
	for _, s := range order {
		if terminal[s] {
			ends = append(ends, s)
		}
	}
	// some returns one state in n, but at most limit of them.
	some := func(from []randomState, n, limit int) map[randomState]bool {
		set := map[randomState]bool{}
		for range min(limit, 1+len(from)/n) {
			if len(from) > 0 {
				set[from[rng.IntN(len(from))]] = true
			}
		}
		return set
	}
	// fault returns a function that fails or panics in a few states, or
	// never.
	fault := func(name string, from []randomState, odds int) func(randomState) error {
		if rng.IntN(odds) != 0 {
			return func(randomState) error { return nil }
		}
		fails, panics := some(from, 20, 3), some(from, 20, 3)
		return func(s randomState) error {
			if panics[s] {
				panic(fmt.Sprintf("%s panics in %v", name, s))
			}
			if fails[s] {
				return Violation(fmt.Sprintf("%s fails in %v", name, s))
			}
			return nil
		}
	}
	// condition returns a predicate that holds in one state in n and can
	// panic in others.
	condition := func(name string, n int) func(randomState) bool {
		holds, bad := some(order, n, len(order)), fault(name, order, 3)
		return func(s randomState) bool {
			if err := bad(s); err != nil {
				panic(err)
			}
			return holds[s]
		}
	}
	m.Check = fault("check", order, 6)
	m.Terminal = fault("terminal", ends, 4)
	offer, badOffer := m.Offer, fault("offer", order, 12)
	last := rng.IntN(m.Actors)
	m.Offer = func(s randomState, i int) (string, int) {
		if i == last {
			if err := badOffer(s); err != nil {
				panic(err)
			}
		}
		return offer(s, i)
	}
	if delay, bad := m.Delay, fault("delay", order, 6); delay != nil {
		m.Delay = func(s randomState) time.Duration {
			if err := bad(s); err != nil {
				panic(err)
			}
			return delay(s)
		}
	}
	m.Site = func(randomState, int) string { return "site" }
	var o Options
	if rng.IntN(3) == 0 {
		bad := fault("transition", order, 2)
		m.CheckTransition = func(_ randomState, _ Choice, after randomState) error { return bad(after) }
	}
	if rng.IntN(2) == 0 {
		m.Eventually = condition("eventually", 1+rng.IntN(8))
	}
	if m.Eventually == nil || rng.IntN(3) == 0 {
		for i := range rng.IntN(3) {
			name := fmt.Sprintf("response %d", i)
			m.Responses = append(m.Responses, Response[randomState]{name, condition(name+" when", 1+rng.IntN(8)), condition(name+" then", 1+rng.IntN(4))})
		}
	}
	if m.hasProgress() {
		o.Stutter, o.WeakFair = rng.IntN(4) == 0, rng.IntN(3) == 0
		if rng.IntN(4) == 0 {
			o.FairActions = []Action{func(c Choice) bool { return c.Actor == 0 }}
		}
	}
	if rng.IntN(4) == 0 {
		o.MaxSteps = 1 + rng.IntN(12)
	}
	switch rng.IntN(4) {
	case 0:
		o.Workers = 3
	case 1:
		m.bind.Goals = []Goal[randomState]{{"goal", condition("goal", 1+rng.IntN(20))}, {"unreached", func(randomState) bool { return false }}}
	}
	return m, o
}

// TestRandomReplay replays the failures of machines whose callbacks fail in
// random states. The replay has to call them in the order of the search, or
// it stops for another reason.
func TestRandomReplay(t *testing.T) {
	seeds := uint64(10000)
	if testing.Short() {
		seeds = 2000
	}
	causes := map[string]int{}
	for seed := range seeds {
		p := newRandomProgram(seed)
		m, o := faultyMachine(&p, seed)
		_, err := m.Explore(o)
		f, ok := err.(*Failure)
		if !ok {
			continue
		}
		words := strings.Fields(withoutStack(f.Cause))
		causes[strings.Join(slices.DeleteFunc(words, func(w string) bool { return strings.ContainsAny(w, "0123456789{") }), " ")]++
		if strings.Contains(f.Details, "did not reproduce") {
			t.Errorf("seed %d: %v", seed, err)
		}
		replay := o
		for _, path := range [][]Choice{f.Path, f.Reproducer()} {
			replay.Schedule = Schedule(path)
			_, err := m.Explore(replay)
			g, ok := err.(*Failure)
			if !ok {
				t.Errorf("seed %d: replay of %s ended with %v\nwant %v", seed, replay.Schedule, err, f)
			} else if FailureSignature(g.Cause) != FailureSignature(f.Cause) || !slices.Equal(g.Path, path) {
				t.Errorf("seed %d: replay of %s ended after %s with %s\nwant %s", seed, replay.Schedule, Schedule(g.Path), withoutStack(g.Cause), withoutStack(f.Cause))
			}
		}
	}
	for cause, n := range causes {
		t.Log(n, cause)
	}
}
