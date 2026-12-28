package schedtest

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/loov/schedtest/internal/symcheck"
)

// publishScenario lets each of three workers publish its slot, and a later step
// of another worker finds that it is not its own.
func publishScenario(s *Scenario) {
	var mu sync.Mutex
	slots, done := make([]int, 3), false
	var p *int
	for id := range checkedWorker(3) {
		s.Go("worker", func(*Actor) {
			mu.Lock()
			if p == nil {
				p = &slots[id]
			}
			mu.Unlock()
			mu.Lock()
			if !done && p != &slots[id] {
				panic("found")
			}
			done = true
			mu.Unlock()
		})
	}
	Lanes(s, 0, slots)
}

// swapped is the state of a machine that fails in its last step if the second
// actor ran first.
type swapped struct{ Order, Done int }

func swappedMachine() Machine[swapped] {
	m := Machine[swapped]{
		Actors: 2,
		Offer: func(s swapped, i int) (string, int) {
			if i == 0 && s.Done == 3 {
				return "last", 1
			}
			return "go", max(1-s.Done>>i&1-s.Done>>2, 0)
		},
		Resume: func(s swapped, c Choice) swapped {
			if s.Done == 0 {
				s.Order = c.Actor + 1
			}
			if c.Label == "last" {
				s.Done = 7
			}
			s.Done |= 1 << c.Actor
			return s
		},
		Check: func(s swapped) error {
			if s.Done == 7 && s.Order == 2 {
				return errors.New("found")
			}
			return nil
		},
		Unstarted: func(s swapped, i int) bool { return s.Done>>i&1 == 0 },
		Access:    func(swapped, int) Access { return Access{Unknown: true} },
	}
	m.StorageBytes = func() int64 { return 1 }
	m.Mutation = &Mutation[swapped]{
		Bind: func(j *Journal, s *swapped) {
			var frames [2]int // the actors keep nothing of their own
			TrackPart(j, &s.Order)
			TrackPart(j, &s.Done)
			TrackPart(j, &frames[0])
			TrackPart(j, &frames[1])
		},
		Offer:  func(s *swapped, i int) (string, int) { return m.Offer(*s, i) },
		Access: func(*swapped, int) Access { return Access{Unknown: true} },
		Apply:  func(s *swapped, c Choice) { *s = m.Resume(*s, c) },
	}
	return m
}

// symmetryModes gives a value for each option that a search with Symmetry can
// be combined with, or none if the option does not change how it merges.
var symmetryModes = map[string][]any{
	"Stutter":         {true},
	"OnCover":         {func(Witness) {}},
	"Storage":         {func(StorageStats) {}},
	"Graph":           {&StateGraph{}},
	"Auto":            {true},
	"Reduction":       {ReductionPartialOrder, ReductionDynamicOrder, ReductionDPOR, ReductionEntry},
	"Exact":           {true},
	"Audit":           {true},
	"Profile":         {&Profile{}},
	"Iterative":       {true},
	"TimeLimit":       {time.Hour},
	"Seed":            {int64(3)},
	"Coverage":        {true},
	"PreemptionBound": {new(int)},
	"Checkpoint":      {&Checkpoint{}},
	"FairActions":     {[]Action{func(Choice) bool { return true }}},
	"WeakFair":        {true},
	"Compact":         {true},
	"Rescan":          {true},
	"ExpectedStates":  {10},
	"Verify":          {true},
	"Workers":         {3},
	"Symmetry":        {true},
	"Schedule":        {},
	"Exhaustive":      {true},
	"MaxBytes":        {int64(1 << 40)},
	"MaxRuns":         {1 << 20},
	"MaxSteps":        {100},
	"Trace":           {func([]Choice) {}},
}

// TestSymmetryModes combines Symmetry with every other option, every pair of
// them and every callback that a caller can replace, on machines whose actors
// only seem to be interchangeable. Each search has to find the failure or
// refuse. A new option, reduction or callback fails the test until it is here.
func TestSymmetryModes(t *testing.T) {
	var single []func(*Options)
	var names []string
	add := func(name string, set func(*Options)) { names, single = append(names, name), append(single, set) }
	for i, row := range optionTable {
		values, ok := symmetryModes[row.name]
		if !ok {
			t.Errorf("no values for Options.%s", row.name)
		}
		for _, v := range values {
			add(fmt.Sprintf("%s %v", row.name, reflect.TypeOf(v)), func(o *Options) {
				f := reflect.ValueOf(o).Elem().Field(i)
				f.Set(reflect.ValueOf(v).Convert(f.Type()))
			})
		}
	}
	if n := len(symmetryModes["Reduction"]); n != int(ReductionEntry) || (Options{Reduction: ReductionEntry + 1}).validate() == nil {
		t.Errorf("%d reductions", n)
	}
	// Each pair includes an option with itself, which is the option alone.
	var modes []Options
	var labels []string
	for i := range single {
		for j := range i + 1 {
			o := Options{Symmetry: true}
			single[i](&o)
			single[j](&o)
			modes, labels = append(modes, o), append(labels, names[i]+", "+names[j])
		}
	}

	defer func() { symcheck.Fault = 0 }()
	symcheck.Fault = symcheck.Ref
	compiled := func() Machine[ModelState] {
		m, err := Compile(publishScenario)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	missed := compiled()
	missed.untested = true
	if _, err := missed.Explore(Options{Symmetry: true}); err != nil {
		t.Fatal("the fault hides no failure:", err)
	}
	ran := map[string]int{}
	for i, o := range modes {
		runSymmetryMode(t, ran, "lanes", labels[i], compiled(), o)
	}
	// Any replaced callback leaves the lane walk.
	for _, row := range machineHooks {
		if row.use&inWalk == 0 {
			continue
		}
		for _, o := range []Options{{Symmetry: true}, {Symmetry: true, Reduction: ReductionDPOR}, {Symmetry: true, Workers: 3}, {Symmetry: true, Reduction: ReductionPartialOrder}} {
			m := compiled()
			f := reflect.ValueOf(&m).Elem().FieldByName(row.name)
			if f.Kind() != reflect.Func || f.IsNil() {
				// Another program, or a condition that Symmetry refuses.
				continue
			}
			was := reflect.ValueOf(f.Interface())
			f.Set(reflect.MakeFunc(f.Type(), was.Call))
			name := fmt.Sprintf("replaced %s, reduction %d, workers %d", row.name, o.Reduction, o.Workers)
			runSymmetryMode(t, ran, "lanes", name, m, o)
		}
	}
	// So does a declaration on top of the one that the compiler found.
	runSymmetryMode(t, ran, "lanes", "Interchangeable", compiled().Interchangeable(0, 3), Options{Symmetry: true})
	symcheck.Fault = 0

	hand := swappedMachine().Interchangeable(0, 2)
	keyed := swappedMachine()
	keyed.Canonical = func(s swapped) swapped { s.Order = 0; return s }
	picked := swappedMachine()
	picked.Canonical = func(s swapped) swapped { return s }
	picked.Representative = func(s swapped, i int) bool { return s.Done != 0 || i == 0 }
	for kind, m := range map[string]Machine[swapped]{"Interchangeable": hand, "Canonical": keyed, "Representative": picked} {
		m.untested = true
		if _, err := m.Explore(Options{Symmetry: true}); err != nil {
			t.Fatal(kind, "hides no failure:", err)
		}
		m.untested = false
		for i, o := range modes {
			runSymmetryMode(t, ran, kind, labels[i], m, o)
		}
	}
	for _, kind := range []string{"lanes", "Interchangeable", "Canonical", "Representative"} {
		if ran[kind] < 50 {
			t.Errorf("only %d searches of %s ran", ran[kind], kind)
		}
	}
	t.Log(ran)
}

func runSymmetryMode[S comparable](t *testing.T, ran map[string]int, kind, name string, m Machine[S], o Options) {
	t.Helper()
	if o.Checkpoint != nil {
		o.Checkpoint = new(Checkpoint)
	}
	if o.PreemptionBound != nil {
		o.PreemptionBound = new(int)
	}
	st, err := m.Explore(o)
	switch {
	case has[*Failure](err) || err != nil && strings.Contains(err.Error(), "missed exhaustive failure"):
		ran[kind]++
	case err == nil:
		t.Errorf("%s with %s passes: %+v", kind, name, st)
	case m.validate(o) == nil && (!strings.Contains(err.Error(), "schedtest: ") || strings.Contains(err.Error(), "plan bug")):
		t.Errorf("%s with %s: %v", kind, name, err)
	}
}

// TestSymmetryGroupTest tests workers that look at their index as if they were a
// Group, which refuses them.
func TestSymmetryGroupTest(t *testing.T) {
	for _, last := range []int{2, 3} {
		same := last == 3 // no worker has that index
		m, err := CompileCase(last, func(s *Scenario, last int) {
			sum := 0
			for range 3 {
				s.Go("add", func(a *Actor) {
					sum++
					a.Step("next")
					if a.Index() == last {
						sum *= 2
					}
				})
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		m.testSymmetry = func(deadline time.Time) func(ModelState) error {
			return m.model.visitTest([]*laneChecker{m.model.groupChecker(group{0, 3}, deadline)})
		}
		m.Canonical = func(s ModelState) ModelState { return s }
		m.built = nil
		for _, o := range []Options{{Symmetry: true}, {Symmetry: true, Reduction: ReductionDPOR}, {Symmetry: true, Graph: new(StateGraph)}, {Symmetry: true, Workers: 2}} {
			m.model.asymmetric = ""
			if st, err := m.Explore(o); err != nil || !st.Complete || same != (st.SymmetryDropped == "") {
				t.Errorf("same %v: %+v %v", same, st, err)
			}
		}
	}
}

// counting is the state of two actors that count to a limit. Order tells who
// made both reach the same count.
type counting struct{ A, B, Order int }

// countingMachine lets the first of two actors that count to n hang at the count
// hang if the second one was last to reach the count same. Its key leaves Order
// out, so a search with it can miss the failure.
func countingMachine(n, same, hang int) Machine[counting] {
	m := Machine[counting]{
		Actors: 2,
		Offer: func(s counting, i int) (string, int) {
			c := s.A
			if i == 1 {
				c = s.B
			}
			if c == n || c == hang && i == 0 && s.Order == 2 {
				return "", 0
			}
			return "count", 1
		},
		Resume: func(s counting, c Choice) counting {
			if c.Actor == 0 {
				s.A++
			} else {
				s.B++
			}
			if s.A == same && s.B == same {
				s.Order = c.Actor + 1
			}
			return s
		},
		Terminal: func(s counting) error {
			if s.A != n || s.B != n {
				return errors.New("stuck")
			}
			return nil
		},
		Canonical: func(s counting) counting { return counting{min(s.A, s.B), max(s.A, s.B), 0} },
		Access:    func(counting, int) Access { return Access{Unknown: true} },
	}
	m.Mutation = &Mutation[counting]{
		Bind: func(j *Journal, s *counting) {
			TrackPart(j, &s.Order)
			TrackPart(j, &s.A)
			TrackPart(j, &s.B)
		},
		Offer:  func(s *counting, i int) (string, int) { return m.Offer(*s, i) },
		Access: func(*counting, int) Access { return Access{Unknown: true} },
		Apply:  func(s *counting, c Choice) { *s = m.Resume(*s, c) },
	}
	return m
}

// TestSymmetrySampleSize gives a machine a wrong key whose states differ only
// after more steps than the smallest sample covers. The sample has to grow with
// the search in every mode.
func TestSymmetrySampleSize(t *testing.T) {
	m := countingMachine(50, 1, 25)
	for _, mode := range []Options{{}, {Workers: 3}, {Reduction: ReductionDPOR}, {Compact: true}, {Compact: true, Audit: true}, {MaxRuns: 1 << 20}, {Graph: new(StateGraph)}} {
		mode.Symmetry = true
		m.untested = true
		// DPOR and several workers can reach a failing state first.
		if st, err := m.Explore(mode); mode.Workers == 0 && mode.Reduction == ReductionNone && (err != nil || st.States <= symcheck.States) {
			t.Fatalf("%+v: %+v %v", mode, st, err)
		}
		m.untested = false
		if st, err := m.Explore(mode); err == nil {
			t.Errorf("%+v passes: %+v", mode, st)
		}
	}
}

// TestSymmetrySampleFactor searches with wrong keys that hide a failure. A test
// with the steps of the search misses 28 of them, and one with four times as
// many still misses three.
func TestSymmetrySampleFactor(t *testing.T) {
	wrong := 0
	for _, n := range []int{4, 10, 20, 30, 50, 100} {
		for _, same := range []int{1, 2, n / 2} {
			for _, hang := range []int{n / 4, n / 2, 3 * n / 4, n - 1} {
				m := countingMachine(n, same, hang)
				if _, err := m.Explore(Options{}); err == nil {
					continue
				}
				m.untested = true
				if _, err := m.Explore(Options{Symmetry: true}); err != nil {
					continue
				}
				m.untested = false
				wrong++
				if st, err := m.Explore(Options{Symmetry: true}); err == nil {
					t.Errorf("to %d, same %d, hang %d: missed by %+v", n, same, hang, st)
				}
			}
		}
	}
	if wrong != 65 {
		t.Errorf("%d wrong keys hide a failure, want 65", wrong)
	}
}

// TestSymmetryCut ends the test of a hand-written machine by each limit of the
// search. The result may not count as complete then, and it has to tell why. No
// time limit goes with Workers.
func TestSymmetryCut(t *testing.T) {
	synctest.Test(t, testSymmetryCut)
}

func testSymmetryCut(t *testing.T) {
	exchanged := swappedMachine().Interchangeable(0, 2)
	unordered := swappedMachine()
	unordered.Canonical = func(s swapped) swapped { s.Order = 0; return s }
	for name, m := range map[string]Machine[swapped]{"Interchangeable": exchanged, "Canonical": unordered} {
		for _, mode := range []Options{{}, {Reduction: ReductionDPOR}, {Compact: true}} {
			mode.Symmetry = true
			var steps, search atomic.Int64
			var late time.Time
			resume := m.Resume
			m := m
			m.Check = nil // it would fail, which ends the search before the test
			m.Resume = func(s swapped, c Choice) swapped {
				if steps.Add(1) > search.Load() {
					time.Sleep(time.Until(late))
				}
				return resume(s, c)
			}
			m.StorageBytes = func() int64 {
				if n := search.Load(); n > 0 && steps.Load() > n {
					return 100
				}
				return 1
			}
			m.untested = true
			full, err := m.Explore(mode)
			if err != nil || !full.Complete {
				t.Fatal(full, err)
			}
			// The mutation plan of Compact does not call Resume.
			search.Store(max(steps.Swap(0), 1))
			m.untested = false
			reports := 0
			mode.Storage = func(StorageStats) { reports++ }

			mode.TimeLimit = 100 * time.Millisecond
			late = time.Now().Add(mode.TimeLimit)
			st, err := m.Explore(mode)
			if err != nil || st.Complete || st.BoundComplete || !strings.Contains(st.SymmetryDropped, "the time limit ended") || st.States != full.States || reports != 1 {
				t.Errorf("%s %+v: %+v %v, %d reports", name, mode, st, err, reports)
			}

			if !mode.Compact {
				mode.TimeLimit, mode.MaxBytes, late, reports = 0, 10, time.Time{}, 0
				steps.Store(0)
				st, err = m.Explore(mode)
				if err != nil || st.Complete || st.BoundComplete || st.SymmetryDropped != outOfBytes || st.States != full.States || reports != 1 {
					t.Errorf("%s %+v: %+v %v, %d reports", name, mode, st, err, reports)
				}
			}
		}
	}
}

// apart is the state of two actors that take one step each, and Who the actor
// that came first or last.
type apart struct{ Who, Steps int }

// TestSymmetrySampleChecks breaks one condition of the symmetry at a time, so
// that only one part of the test can notice.
func TestSymmetrySampleChecks(t *testing.T) {
	first := func() Machine[apart] {
		return Machine[apart]{
			Actors:    2,
			Unstarted: func(s apart, i int) bool { return s.Who != i+1 && s.Steps < 2 },
			Offer:     func(s apart, i int) (string, int) { return "go", max(1-s.Steps, 0) },
			Resume: func(s apart, c Choice) apart {
				if s.Steps++; s.Steps == 1 {
					return apart{c.Actor + 1, 1}
				}
				return apart{0, s.Steps}
			},
		}
	}
	keyed := func(m Machine[apart]) Machine[apart] {
		m.Canonical = func(s apart) apart { s.Who = 0; return s }
		return m
	}
	waits := func(s apart) time.Duration { return time.Duration(s.Who) }
	for _, test := range []struct {
		want string
		m    func() Machine[apart]
	}{
		{"states with one canonical key have different clock steps", func() Machine[apart] {
			m := keyed(first())
			m.Delay = waits
			return m
		}},
		{"Representative leaves out a step that no other actor stands for", func() Machine[apart] {
			m := first()
			m.Canonical = func(s apart) apart { return s }
			m.Representative = func(s apart, i int) bool { return s.Steps > 0 || i == 0 }
			return m
		}},
		{"swapping actors 0 and 1 changes clock", func() Machine[apart] {
			m := first()
			m.Delay = waits
			return m.Interchangeable(0, 2)
		}},
		{"swapping actors 0 and 1 changes the checks", func() Machine[apart] {
			m := first()
			m.Check = func(s apart) error {
				if s.Who == 2 {
					return errors.New("found")
				}
				return nil
			}
			return m.Interchangeable(0, 2)
		}},
		{"swapping actors 0 and 1 changes enabled choices", func() Machine[apart] {
			m := first()
			offer := m.Offer
			m.Offer = func(s apart, i int) (string, int) {
				if s.Who == 2 && i == 0 {
					return "more", 1
				}
				return offer(s, i)
			}
			return m.Interchangeable(0, 2)
		}},
		{"swapping actors 0 and 1 changes state identity", func() Machine[apart] {
			// Both actors have two steps. The last one leads to the same
			// state for either order, except after two of the first actor.
			m := first()
			m.Offer = func(s apart, i int) (string, int) { return "go", max(2-s.Steps, 0) }
			resume := m.Resume
			m.Resume = func(s apart, c Choice) apart {
				if s.Who == 1 && c.Actor == 0 {
					return apart{3, 2}
				}
				return resume(s, c)
			}
			return m.Interchangeable(0, 2)
		}},
	} {
		m := test.m()
		m.untested = true
		if st, err := m.Explore(Options{Symmetry: true}); err != nil || !st.Complete {
			t.Errorf("%s: %+v %v", test.want, st, err)
		}
		m.untested = false
		if st, _ := m.Explore(Options{Symmetry: true}); !strings.HasSuffix(st.SymmetryDropped, test.want) {
			t.Errorf("%s: %+v", test.want, st)
		}
	}
}

// TestSymmetrySampleLimit counts the steps that the test takes. Without
// symmetry the actors reach far more states than with it.
func TestSymmetrySampleLimit(t *testing.T) {
	const actors, steps = 4, 7
	calls := 0
	m := Machine[[actors]int]{
		Actors:    actors,
		Unstarted: func(s [actors]int, i int) bool { return s[i] == 0 },
		Offer:     func(s [actors]int, i int) (string, int) { return "go", min(steps-s[i], 1) },
		Resume:    func(s [actors]int, c Choice) [actors]int { calls++; s[c.Actor]++; return s },
		Canonical: func(s [actors]int) [actors]int { slices.Sort(s[:]); return s },
	}
	for name, m := range map[string]Machine[[actors]int]{"Canonical": m, "Interchangeable": m.Interchangeable(0, actors)} {
		calls = 0
		st, err := m.Explore(Options{Symmetry: true})
		if err != nil || !st.Complete || st.SymmetryDropped != "" {
			t.Fatal(name, st, err)
		}
		// The test finishes the last state, which takes a step of each actor.
		limit := sampleSteps(st.Steps)
		if calls-st.Steps < limit || calls-st.Steps >= limit+actors {
			t.Errorf("%s: the test takes %d steps after %d, want %d", name, calls-st.Steps, st.Steps, limit)
		}
	}
	for steps, want := range map[int]int{1: 1000, 990: 7920, 50_000: 100_000, 1_000_000: 1_000_000} {
		if n := sampleSteps(steps); n != want {
			t.Errorf("%d steps after %d, want %d", n, steps, want)
		}
	}
}

// TestReservoir takes some elements while it adds others. Early and late ones
// have to come out equally often.
func TestReservoir(t *testing.T) {
	const limit, rounds = 50, 400
	random := rand.New(rand.NewPCG(1, 2))
	early, taken := 0, 0
	for range rounds {
		r := reservoir[int]{random: random, limit: limit}
		for i := range 1000 {
			r.add(i)
			if len(r.open) > limit {
				t.Fatal(len(r.open), "elements")
			}
			if i%100 == 99 {
				r.take()
			}
		}
		for len(r.open) > 0 {
			if taken++; r.take() < 500 {
				early++
			}
		}
	}
	// The takes above removed a few more of the early ones.
	if share := float64(early) / float64(taken); share < 0.46 || share > 0.52 {
		t.Errorf("%.3f of the elements come from the first half", share)
	}
}

// In first-entry order a search of eight actors with one step each takes eight
// steps, while the full graph has 1024. Only the actors of the last swap differ.
func TestSymmetrySampleSwaps(t *testing.T) {
	const actors = 8
	type state struct {
		done [actors]bool
		last bool // the last actor went first
	}
	failure := errors.New("the last actor went first")
	m := Machine[state]{
		Actors:    actors,
		Unstarted: func(s state, i int) bool { return !s.done[i] },
		Offer: func(s state, i int) (string, int) {
			if s.done[i] {
				return "", 0
			}
			return "go", 1
		},
		Resume: func(s state, c Choice) state {
			s.last = s.last || c.Actor == actors-1 && s.done == [actors]bool{}
			s.done[c.Actor] = true
			return s
		},
		Check: func(s state) error {
			if s.last && !slices.Contains(s.done[:], false) {
				return failure
			}
			return nil
		},
	}.Interchangeable(0, actors)
	st, err := m.Explore(Options{Symmetry: true})
	if !errors.Is(err, failure) || st.SymmetryDropped == "" {
		t.Errorf("%+v %v", st, err)
	}
	x := symmetrySample[state]{Machine: &m, random: rand.New(rand.NewPCG(1, 2)), steps: sampleFloor, stop: func() error { return nil }}
	if x.swap(actors-2, 0, sampleFloor) == nil {
		t.Error("the swap of the last two actors passes")
	}
}

// TestSymmetrySampleReturn has a check that fails when a step returns to the
// initial state. The search applies it there, though not before the first step.
func TestSymmetrySampleReturn(t *testing.T) {
	failure := errors.New("returned to the start")
	atStart := func(s int) error {
		if s == 0 {
			return failure
		}
		return nil
	}
	// States 0 and 3 lead to 1 and 2. State 1 leads to 3 and state 2 to 0, but
	// the search merges state 2 into state 1.
	m := Machine[int]{
		Actors: 1,
		Offer:  func(s, i int) (string, int) { return "go", 1 + boolCount(s == 0 || s == 3) },
		Resume: func(s int, c Choice) int {
			switch s {
			case 1:
				return 3
			case 2:
				return 0
			}
			return c.Variant + 1
		},
		Canonical: func(s int) int { return min(s, 3-s) },
		Check:     atStart,
	}
	st, err := m.Explore(Options{Symmetry: true})
	if st.Complete || !strings.Contains(st.SymmetryDropped, "left out") || !errors.Is(err, failure) {
		t.Errorf("%+v %v", st, err)
	}

	loop := Machine[int]{
		Actors:    2,
		Offer:     func(s, i int) (string, int) { return "loop", 1 },
		Resume:    func(s int, c Choice) int { return s },
		Unstarted: func(s, i int) bool { return false },
		Check:     atStart,
	}.Interchangeable(0, 2)
	err = loop.sampleSymmetry(Stats{}, time.Time{}, nil)
	if err == nil || !strings.HasSuffix(err.Error(), "changes the checks") {
		t.Error("the swaps miss it:", err)
	}
}

func boolCount(x bool) int {
	if x {
		return 1
	}
	return 0
}

// TestSymmetrySlowSteps uses up each limit with the first of many steps from one
// state. The test may not take another one then, as the search would not.
func TestSymmetrySlowSteps(t *testing.T) {
	for _, exchange := range []bool{false, true} {
		for _, storage := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				sampling, calls := false, 0
				m := Machine[int]{
					Actors: 2,
					Offer:  func(s, i int) (string, int) { return "go", 50 * (1 - s) },
					Resume: func(int, Choice) int {
						if sampling {
							calls++
							time.Sleep(time.Second)
						}
						return 1
					},
					Canonical:    func(s int) int { return s },
					Unstarted:    func(s, i int) bool { return s == 0 },
					StorageBytes: func() int64 { return int64(calls + 1) },
				}
				if exchange {
					m = m.Interchangeable(0, 2)
				}
				// Nothing calls Resume between the last path and the test.
				paths := 0
				o := Options{Symmetry: true, Trace: func([]Choice) { paths++ }}
				full, err := m.Explore(o)
				if err != nil || !full.Complete {
					t.Fatal(full, err)
				}
				paths = 0
				o.Trace = func([]Choice) { paths++; sampling = paths == full.Runs }
				want := outOfTime
				if o.TimeLimit = time.Second; storage {
					o.TimeLimit, o.MaxBytes, want = 0, 1, outOfBytes
				}
				st, err := m.Explore(o)
				if err != nil || st.Complete || st.BoundComplete || st.States != full.States || calls != 1 || st.SymmetryDropped != want {
					t.Errorf("exchange %v, storage %v: %+v %v, %d calls", exchange, storage, st, err, calls)
				}
			})
		}
	}
}

// TestSymmetryLateEnd uses up a limit in the last callback, after which nothing
// is left to do. That is a complete test, and for the time a complete search.
func TestSymmetryLateEnd(t *testing.T) {
	for _, symmetry := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			slow := !symmetry
			m := Machine[int]{
				Actors:    1,
				Offer:     func(s, i int) (string, int) { return "go", 1 - s },
				Resume:    func(int, Choice) int { return 1 },
				Canonical: func(s int) int { return s },
				Terminal: func(int) error {
					if slow {
						time.Sleep(time.Second)
					}
					return nil
				},
			}
			st, err := m.Explore(Options{Symmetry: symmetry, TimeLimit: time.Second, Trace: func([]Choice) { slow = true }})
			if err != nil || !st.Complete || st.SymmetryDropped != "" {
				t.Errorf("symmetry %v: %+v %v", symmetry, st, err)
			}
			steps, resume := int64(0), m.Resume
			m.Resume = func(s int, c Choice) int { steps++; return resume(s, c) }
			m.StorageBytes = func() int64 { return steps }
			if st, err := m.Explore(Options{Symmetry: symmetry, MaxBytes: 1}); err != nil || !st.Complete || st.SymmetryDropped != "" {
				t.Errorf("symmetry %v, storage: %+v %v", symmetry, st, err)
			}
			if steps != 1+int64(boolCount(symmetry)) {
				t.Errorf("symmetry %v: %d steps", symmetry, steps)
			}
		})
	}
}

// TestSymmetryCompiledCut ends the test of a compiled program between two
// steps. It found nothing then, so a later search may merge states.
func TestSymmetryCompiledCut(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		slots := make([]int, 3)
		for id := range checkedWorker(3) {
			s.Go("worker", func(*Actor) { slots[id] = 1 })
		}
		Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	o := Options{Symmetry: true, Graph: new(StateGraph)}
	want, err := m.Explore(o)
	if err != nil || want.SymmetryDropped != "" {
		t.Fatal(want, err)
	}
	late := m
	late.testSymmetry = func(time.Time) func(ModelState) error { return m.testSymmetry(time.Unix(1, 0)) }
	o.Graph = new(StateGraph)
	if st, err := late.Explore(o); err != nil || st.SymmetryDropped != outOfTime {
		t.Errorf("%+v %v", st, err)
	}
	o.Graph = new(StateGraph)
	if st, err := m.Explore(o); err != nil || st != want {
		t.Errorf("%+v %v, want %+v", st, err, want)
	}
}

// TestSymmetryRestartTime lets the first search take most of the time. The
// second one never ends by itself.
func TestSymmetryRestartTime(t *testing.T) {
	synctest.Test(t, testSymmetryRestartTime)
}

func testSymmetryRestartTime(t *testing.T) {
	const limit, first = 600 * time.Millisecond, 500 * time.Millisecond
	steps := 0
	m := Machine[apart]{
		Actors: 2,
		Offer:  func(apart, int) (string, int) { return "go", 1 },
		Resume: func(s apart, c Choice) apart {
			if steps++; steps == 1 {
				time.Sleep(first)
			}
			time.Sleep(time.Millisecond)
			if s.Steps++; s.Steps == 1 {
				s.Who = c.Actor + 1
			}
			return s
		},
		Canonical: func(s apart) apart {
			if s.Steps == 1 {
				s.Who = 0
			}
			s.Steps = min(s.Steps, 2)
			return s
		},
	}
	start := time.Now()
	st, err := m.Explore(Options{Symmetry: true, TimeLimit: limit})
	if err != nil || st.Complete || st.SymmetryDropped == "" || st.States < 5 {
		t.Errorf("%+v %v", st, err)
	}
	if d := time.Since(start); d > limit+first/2 {
		t.Errorf("both searches took %s", d)
	}
}

// TestSymmetryDropped checks that both searches together keep to MaxRuns, that
// Storage hears of one of them, and that Explain knows about the first one.
func TestSymmetryDropped(t *testing.T) {
	defer func() { symcheck.Fault = 0 }()
	symcheck.Fault = symcheck.Scan
	setup := func(s *Scenario) {
		laneReader(s, func(a *Actor, mu *sync.Mutex, slots []int, total *int) {
			mu.Lock()
			first := slots[2]
			mu.Unlock()
			a.Step("one")
			if first > 1 {
				panic("found")
			}
		}, 200)
	}
	m, err := Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	o := Options{Symmetry: true, TimeLimit: time.Hour}
	if s := m.Explain(o); strings.Contains(s, "not used") {
		t.Error(s)
	}
	full, _ := m.Explore(Options{})
	reports := 0
	o.Storage = func(StorageStats) { reports++ }
	st, err := m.Explore(o)
	if reports != 1 {
		t.Errorf("%d reports of the storage", reports)
	}
	if err != nil || !st.Complete || st.SymmetryDropped == "" || st.States != full.States || st.Runs <= full.Runs || st.Steps <= full.Steps {
		t.Errorf("%+v %v, without Symmetry %+v", st, err, full)
	}
	if s := m.Explain(o); !strings.Contains(s, "not used because "+st.SymmetryDropped) {
		t.Error(s)
	}
	again, _ := m.Explore(o)
	if again.SymmetryDropped != st.SymmetryDropped || again.Steps != full.Steps {
		t.Errorf("%+v", again)
	}
	for _, runs := range []int{1, full.Runs / 2, full.Runs} {
		m, _ := Compile(setup)
		reports = 0
		st, err := m.Explore(Options{Symmetry: true, MaxRuns: runs, Storage: o.Storage})
		if err != nil || st.Complete || st.Runs > runs || reports != 1 {
			t.Errorf("%d runs: %+v %v", runs, st, err)
		}
	}
}

// TestSymmetryReplacedCheck installs checks that tell the workers of a
// symmetric program apart. The search may not merge states then.
func TestSymmetryReplacedCheck(t *testing.T) {
	compiled := func() Machine[ModelState] {
		m, err := Compile(func(s *Scenario) {
			slots := make([]int, 3)
			for id := range checkedWorker(3) {
				s.Go("worker", func(*Actor) { slots[id] = 1 })
			}
			Lanes(s, 0, slots)
		})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	// last fails if the last worker ended before both others began.
	last := func(m Machine[ModelState]) func(ModelState) error {
		offer := m.Offer
		return func(s ModelState) error {
			for i, want := range []int{1, 1, 0} {
				if _, n := offer(s, i); n != want {
					return nil
				}
			}
			return errors.New("found")
		}
	}
	for _, reduction := range []Reduction{ReductionNone, ReductionPartialOrder, ReductionDPOR} {
		o := Options{Symmetry: true, Reduction: reduction}
		m := compiled()
		m.Check = last(m)
		if s := m.Explain(o); !strings.Contains(s, "replaced Machine.Check") {
			t.Error(s)
		}
		if _, err := m.Explore(Options{}); err == nil {
			t.Fatal("no failure without symmetry")
		}
		st, err := m.Explore(o)
		if err == nil && reduction == ReductionNone || !strings.Contains(st.SymmetryDropped, "Machine.Check") {
			t.Errorf("reduction %d: %+v %v", reduction, st, err)
		}
		m.untested, o.Reduction = true, ReductionNone
		if _, err := m.Explore(o); err != nil {
			t.Error("the merged search finds the failure:", err)
		}
	}
}

func TestSymmetrySampleWideChoice(t *testing.T) {
	m := Machine[int]{Actors: 2, Offer: func(int, int) (string, int) { return "wide", 300 }, Resume: func(s int, c Choice) int { return s }, Canonical: func(s int) int { return s }}
	for _, swap := range []bool{false, true} {
		x := symmetrySample[int]{Machine: &m, random: rand.New(rand.NewPCG(1, 2)), steps: 11, stop: func() error { return nil }}
		until := 0
		var err error
		if swap {
			until = 4
			err = x.swap(0, until, 8)
		} else {
			err = x.keys(8)
		}
		if err != nil || x.steps < until || x.steps > until+1 {
			t.Errorf("swap %v has %d steps left, want %d: %v", swap, x.steps, until, err)
		}
	}
}
