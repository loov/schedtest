package schedtest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/search"
)

// TestVerifyOtherLane checks verification of workers that keep a pointer to
// each other's slot, which stops symmetry from swapping them.
func TestVerifyOtherLane(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		slots := make([]int, 2)
		for id := range 2 {
			s.Go("worker", func(a *Actor) {
				p := &slots[1-id]
				a.Step("pause")
				*p = 1
			})
		}
		Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []Options{{Verify: true}, {Verify: true, Symmetry: true}} {
		if _, err := m.Explore(o); err != nil {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

// choosing describes a scenario in which another actor picks a worker or its slot.
// Every worker keeps the number of its turn.
type choosing = struct {
	Kind    string
	Workers int
}

func choose(s *Scenario, c choosing) {
	kind, workers := c.Kind, c.Workers
	var mu sync.Mutex
	all, next := sync.NewCond(&mu), sync.NewCond(&mu)
	queue := make(chan int)
	slots := make([]struct{ turn, picked int }, workers)
	waiting, turns := 0, 0
	s.Go("other", func(a *Actor) {
		switch kind {
		case "choose":
			k := a.Choose("slot", len(slots))
			slots[k].picked = 1
		case "lock":
			k := a.Choose("slot", len(slots))
			mu.Lock()
			slots[k].picked = 1
			mu.Unlock()
		case "signal":
			mu.Lock()
			for waiting < workers {
				all.Wait()
			}
			mu.Unlock()
			next.Signal()
		case "channel":
			for range workers {
				<-queue
			}
		}
	})
	for id := range workers {
		s.Go("worker", func(a *Actor) {
			if kind == "channel" {
				queue <- 1
			}
			mu.Lock()
			if kind == "signal" {
				waiting++
				all.Signal()
				next.Wait()
			}
			turns++
			slots[id].turn = turns
			next.Signal()
			mu.Unlock()
		})
	}
	Lanes(s, 1, slots)
}

// TestVerifyLaneChoice checks verification of programs that choose a slot or a
// waiting worker. After two workers traded places, the choice of one of them
// corresponds to that of the other.
func TestVerifyLaneChoice(t *testing.T) {
	for _, c := range []choosing{{"choose", 2}, {"choose", 3}, {"lock", 2}, {"signal", 2}, {"channel", 2}} {
		m, err := CompileCase(c, choose)
		if err != nil {
			t.Fatal(c, err)
		}
		full, err := m.Explore(Options{})
		if err != nil {
			t.Fatal(c, err)
		}
		got, err := m.Explore(Options{Symmetry: true, Verify: true})
		if err != nil || got.States >= full.States {
			t.Errorf("%v: %d of %d states, %v", c, got.States, full.States, err)
		}
	}
}

// TestVerifySwaps checks which final states Verify takes for the same one. They
// have to hold the same slots in another order. A search that merged others,
// such as those that differ in whether the picked worker ran first, has to fail.
func TestVerifySwaps(t *testing.T) {
	for _, kind := range []string{"choose", "lock", "signal", "channel"} {
		m, err := CompileCase(choosing{kind, 3}, choose)
		if err != nil {
			t.Fatal(kind, err)
		}
		var final []ModelState
		probe := m
		probe.Terminal = func(s ModelState) error {
			final = append(final, s)
			return m.Terminal(s)
		}
		if _, err := probe.Explore(Options{}); err != nil {
			t.Fatal(kind, err)
		}
		classes, err := search.VerifyExchange(modelMachine(m))
		if err != nil {
			t.Fatal(kind, err)
		}
		slots := func(s ModelState) [3][2]int64 {
			var out [3][2]int64
			for i := range out {
				at := managed(m).indexed.columns[0].base + 2*int64(i)
				out[i] = [2]int64{managed(m).view(s).load(at), managed(m).view(s).load(at + 1)}
			}
			slices.SortFunc(out[:], func(a, b [2]int64) int { return slices.Compare(a[:], b[:]) })
			return out
		}
		same, different := 0, 0
		for i, a := range final {
			for _, b := range final[:i] {
				x, y := a, b
				if v, ok := classes[a]; ok {
					x = v
				}
				if v, ok := classes[b]; ok {
					y = v
				}
				if (x == y) != (slots(a) == slots(b)) {
					t.Fatalf("%s: states with the slots %v and %v count as the same: %v", kind, slots(a), slots(b), x == y)
				}
				if x == y {
					same++
				} else {
					different++
				}
			}
		}
		if same == 0 || (kind == "choose" || kind == "lock") && different == 0 {
			t.Errorf("%s: %d pairs of equal states and %d of others", kind, same, different)
		}
	}
}

// TestVerifyReference checks that Verify refuses the runners that give every
// path states of its own. Two searches of one never reach equal states.
func TestVerifyReference(t *testing.T) {
	for _, mode := range []ModelMode{ModelOptimized, ModelReference, ModelCompare} {
		m, err := ModelConfig{Mode: mode}.Compile(func(s *Scenario) {
			s.Go("a", func(a *Actor) { a.Step("x") })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(Options{Verify: true})
		if refused := err != nil && strings.Contains(err.Error(), "merged states"); refused != (mode != ModelOptimized) || !refused && err != nil {
			t.Errorf("mode %d: %v", mode, err)
		}
	}
}

// A caller's key can hide a nonterminal state behind a terminal one
// even when the machine came from the model.
func TestVerifyCompiledKeySuccessors(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		s.Go("actor", func(a *Actor) {
			if a.Choose("pick", 2) == 1 {
				a.Step("extra")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	gate := m.Resume(m.Initial, Choice{Actor: 0})
	terminal := m.Resume(gate, Choice{Actor: 0})
	m.Canonical = func(s ModelState) ModelState {
		if s == m.Initial || s == gate {
			return s
		}
		return terminal
	}
	for _, opts := range []Options{{Verify: true}, {Verify: true, Symmetry: true}} {
		if st, err := m.Explore(opts); err == nil || st.Complete {
			t.Errorf("%+v %v", st, err)
		}
	}
	m.Canonical = func(s ModelState) ModelState { return s }
	m.Search(t, Options{Verify: true, Symmetry: true})
}

// A compact transition reaches a failure that Resume cannot reach.
// Keep the evidence for errors.As, but never use it as a counterexample.
func TestVerificationDisagreement(t *testing.T) {
	m := search.Machine[int]{Actors: 1,
		Offer:  func(s, _ int) (string, int) { return "do", 1 - s },
		Resume: func(int, Choice) int { return 1 },
		Check:  func(s int) error { return when(s == 2, Violation("bad")) },
		Mutation: &search.Mutation[int]{
			Offer:  func(s *int, _ int) (string, int) { return "do", 1 - *s },
			Bind:   func(j *search.Journal, s *int) { search.TrackPart(j, s) },
			Access: func(*int, int) search.Access { return search.Access{} },
			Apply:  func(s *int, _ Choice) { *s = 2 },
		},
	}
	opts := Options{Compact: true, Verify: true}
	_, err := m.Explore(opts)
	if _, ok := errors.AsType[*Failure](err); !ok {
		t.Fatalf("missing compact failure: %v", err)
	}
	suspect := fmt.Errorf("search: %w", err)
	m.Resume = func(int, Choice) int { return 2 }
	_, err = m.Explore(opts)
	valid, ok := err.(*Failure)
	if !ok {
		t.Fatalf("missing verified failure: %v", err)
	}
	genuine := fmt.Errorf("search: %w", valid)
	if !valid.Matches(genuine) || valid.Matches(suspect) {
		t.Error("matching confused a verification disagreement with a failure")
	}

	previous := command.Current
	defer func() { command.Current = previous }()
	dir := t.TempDir()
	command.Current = command.Request{Reports: dir}
	change := SourceMutation{"source_mutation_test.go", "want !=" + " 41", "want != 42"}
	for i, trial := range []error{suspect, genuine} {
		search.ReportRun(t, command.Machine, opts, Stats{}, trial)
		if records, err := command.Reported(dir); err != nil || len(records) != i {
			t.Errorf("CLI recorded %v, %v", records, err)
		}
		r, err := change.Run(func(ModelConfig) (Stats, error) { return Stats{}, trial })
		if trial == suspect {
			if r.Failure != nil || !errors.Is(err, suspect) {
				t.Errorf("accepted a disputed mutation: %v, %v", r.Failure, err)
			}
		} else if r.Failure != valid || err != nil {
			t.Errorf("lost a verified mutation: %v, %v", r.Failure, err)
		}
	}
	for _, pair := range [][2]error{{suspect, genuine}, {genuine, suspect}} {
		input, err := search.MinimizeInputs(1, func(int) []int { return []int{0} }, func(i int) error { return pair[i] })
		if input != 1 || !errors.Is(err, pair[1]) {
			t.Errorf("shrank %v to %d: %v", pair[1], input, err)
		}
	}
}
