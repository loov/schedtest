package schedtest

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search"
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

type swapped struct{ Order, Done int }

func swappedMachine() search.Machine[swapped] {
	m := search.Machine[swapped]{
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
		Access:    func(swapped, int) search.Access { return search.Access{Unknown: true} },
	}
	m.StorageBytes = func() int64 { return 1 }
	m.Mutation = &search.Mutation[swapped]{
		Bind: func(j *search.Journal, s *swapped) {
			var frames [2]int // the actors keep nothing of their own
			search.TrackPart(j, &s.Order)
			search.TrackPart(j, &s.Done)
			search.TrackPart(j, &frames[0])
			search.TrackPart(j, &frames[1])
		},
		Offer:  func(s *swapped, i int) (string, int) { return m.Offer(*s, i) },
		Access: func(*swapped, int) search.Access { return search.Access{Unknown: true} },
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
	"Profile":         {&search.Profile{}},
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
	for i, row := range search.OptionTable {
		values, ok := symmetryModes[row.Name]
		if !ok {
			t.Errorf("no values for Options.%s", row.Name)
		}
		for _, v := range values {
			add(fmt.Sprintf("%s %v", row.Name, reflect.TypeOf(v)), func(o *Options) {
				f := reflect.ValueOf(o).Elem().Field(i)
				f.Set(reflect.ValueOf(v).Convert(f.Type()))
			})
		}
	}
	if n := len(symmetryModes["Reduction"]); n != int(ReductionEntry) || search.ValidateOptions(Options{Reduction: ReductionEntry + 1}) == nil {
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
	compiled := func() modelMachine {
		m, err := Compile(publishScenario)
		if err != nil {
			t.Fatal(err)
		}
		return modelMachine(m)
	}
	missed := compiled()
	search.TestingBindings(&missed).Untested = true
	if _, err := missed.Explore(Options{Symmetry: true}); err != nil {
		t.Fatal("the fault hides no failure:", err)
	}
	ran := map[string]int{}
	for i, o := range modes {
		runSymmetryMode(t, ran, "lanes", labels[i], compiled(), o)
	}
	// Any replaced callback leaves the lane walk.
	for _, row := range search.MachineHooks {
		if row.Use&search.InWalk == 0 {
			continue
		}
		for _, o := range []Options{{Symmetry: true}, {Symmetry: true, Reduction: ReductionDPOR}, {Symmetry: true, Workers: 3}, {Symmetry: true, Reduction: ReductionPartialOrder}} {
			m := compiled()
			f := reflect.ValueOf(&m).Elem().FieldByName(row.Name)
			if f.Kind() != reflect.Func || f.IsNil() {
				// Another program, or a condition that Symmetry refuses.
				continue
			}
			was := reflect.ValueOf(f.Interface())
			f.Set(reflect.MakeFunc(f.Type(), was.Call))
			name := fmt.Sprintf("replaced %s, reduction %d, workers %d", row.Name, o.Reduction, o.Workers)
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
	for kind, m := range map[string]search.Machine[swapped]{"Interchangeable": hand, "Canonical": keyed, "Representative": picked} {
		search.TestingBindings(&m).Untested = true
		if _, err := m.Explore(Options{Symmetry: true}); err != nil {
			t.Fatal(kind, "hides no failure:", err)
		}
		search.TestingBindings(&m).Untested = false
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

func runSymmetryMode[S comparable](t *testing.T, ran map[string]int, kind, name string, m search.Machine[S], o Options) {
	t.Helper()
	if o.Checkpoint != nil {
		o.Checkpoint = new(Checkpoint)
	}
	if o.PreemptionBound != nil {
		o.PreemptionBound = new(int)
	}
	st, err := m.Explore(o)
	switch {
	case search.Has[*Failure](err) || err != nil && strings.Contains(err.Error(), "missed exhaustive failure"):
		ran[kind]++
	case err == nil:
		t.Errorf("%s with %s passes: %+v", kind, name, st)
	case search.Validate(&m, o) == nil && (!strings.Contains(err.Error(), "schedtest: ") || strings.Contains(err.Error(), "plan bug")):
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
		testBindings(&m).TestSymmetry = func(deadline time.Time) func(ModelState) error {
			return managed(m).visitTest([]*laneChecker{managed(m).groupChecker(group{0, 3}, deadline)})
		}
		m.Canonical = func(s ModelState) ModelState { return s }
		testBindings(&m).Built = nil
		for _, o := range []Options{{Symmetry: true}, {Symmetry: true, Reduction: ReductionDPOR}, {Symmetry: true, Graph: new(StateGraph)}, {Symmetry: true, Workers: 2}} {
			managed(m).asymmetric = ""
			if st, err := m.Explore(o); err != nil || !st.Complete || same != (st.SymmetryDropped == "") {
				t.Errorf("same %v: %+v %v", same, st, err)
			}
		}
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
	testBindings(&late).TestSymmetry = func(time.Time) func(ModelState) error {
		return testBindings(&m).TestSymmetry(time.Unix(1, 0))
	}
	o.Graph = new(StateGraph)
	if st, err := late.Explore(o); err != nil || st.SymmetryDropped != search.OutOfTime {
		t.Errorf("%+v %v", st, err)
	}
	o.Graph = new(StateGraph)
	if st, err := m.Explore(o); err != nil || st != want {
		t.Errorf("%+v %v, want %+v", st, err, want)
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
	compiled := func() modelMachine {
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
		return modelMachine(m)
	}
	// last fails if the last worker ended before both others began.
	last := func(m modelMachine) func(ModelState) error {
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
		search.TestingBindings(&m).Untested, o.Reduction = true, ReductionNone
		if _, err := m.Explore(o); err != nil {
			t.Error("the merged search finds the failure:", err)
		}
	}
}
