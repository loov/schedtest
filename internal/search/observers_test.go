package search

import (
	"errors"
	"math/bits"
	"reflect"
	"testing"
	"time"
)

// TestObserverOverrides checks that replacing plan callbacks also changes the
// observers used by optimized search.
func TestObserverOverrides(t *testing.T) {
	check := func(want int) func(int) error {
		return func(s int) error {
			if s != want {
				return Violation("wrong capture")
			}
			return nil
		}
	}
	m := Machine[int]{
		Check: check(1), Terminal: check(1),
		Delay:          func(int) time.Duration { return time.Second },
		Representative: func(int, int) bool { return true },
	}
	calls := 0
	view := func(s *int) error { calls++; return check(1)(*s) }
	m.BindObservers(Observers[int]{
		Check: view, Terminal: view,
		Delay:          func(*int) time.Duration { calls++; return time.Second },
		Representative: func(*int, int) bool { calls++; return true },
	})
	v := m.observers()
	s := 1
	if v.Check(&s) != nil || v.Terminal(&s) != nil || v.Delay(&s) != time.Second || !v.Representative(&s, 0) || calls != 4 {
		t.Fatal("expected all four observers", calls)
	}
	other := m
	other.Check = check(2)
	other.Terminal = check(2)
	other.Delay = func(int) time.Duration { return 0 }
	other.Representative = func(int, int) bool { return false }
	v = other.observers()
	s = 2
	if v.Check(&s) != nil || v.Terminal(&s) != nil || v.Delay(&s) != 0 || v.Representative(&s, 0) || calls != 4 {
		t.Fatal("observer shadowed a replacement")
	}
	other.Check, other.Terminal, other.Delay, other.Representative = nil, nil, nil, nil
	v = other.observers()
	if v.Check != nil || v.Terminal != nil || v.Delay != nil || v.Representative != nil {
		t.Fatal("observer survived a cleared callback")
	}
	s = 1
	if m.observers().Check(&s) != nil || calls != 5 {
		t.Fatal("copy changed original machine")
	}
}

// TestSymmetricWalkOverrides returns the caller's machine when it changed
// a field that the walk relies on, including Access and Mutation.
func TestSymmetricWalkOverrides(t *testing.T) {
	m := Machine[int]{Actors: 2, Offer: func(int, int) (string, int) { return "", 0 }}
	BindSymmetricWalk(&m, func() Machine[int] { return Machine[int]{Actors: 99} })
	if m.bind.WalkFactory(m).Actors != 99 {
		t.Fatal("unchanged machine did not get the fresh walk")
	}
	changes := map[string]func(*Machine[int]){
		"Access":      func(m *Machine[int]) { m.Access = func(int, int) Access { return Access{} } },
		"ClockAccess": func(m *Machine[int]) { m.ClockAccess = func(int) Access { return Access{} } },
		"Unstarted":   func(m *Machine[int]) { m.Unstarted = func(int, int) bool { return false } },
		"Mutation":    func(m *Machine[int]) { m.Mutation = new(Mutation[int]) },
		"Offer":       func(m *Machine[int]) { m.Offer = func(int, int) (string, int) { return "", 0 } },
		"Responses":   func(m *Machine[int]) { m.Responses = []Response[int]{{}} },
	}
	for name, change := range changes {
		current := m
		change(&current)
		if current.bind.WalkFactory(current).Actors == 99 {
			t.Error(name)
		}
	}
	// These only describe a failure that the walk already found.
	reported := m
	reported.Site = func(int, int) string { return "" }
	reported.Changes = func(int, int) []Change { return nil }
	reported.History = func([]Event) []WaitEdge { return nil }
	if reported.bind.WalkFactory(reported).Actors != 99 {
		t.Error("a machine with other reports lost the fresh walk")
	}
}

// TestSameField compares fields of every kind without panicking. Maps
// compare by identity, and values that cannot be compared count as changed.
func TestSameField(t *testing.T) {
	type nested struct{ S []int }
	same := func(a, b any) bool {
		return sameField(reflect.ValueOf(&a).Elem().Elem(), reflect.ValueOf(&b).Elem().Elem())
	}
	if n := (nested{[]int{1}}); same(n, n) {
		t.Error("uncomparable fields compare equal")
	}
	a, b := map[int]int{}, map[int]int{}
	if !same(a, a) {
		t.Error("a map differs from itself")
	}
	if same(a, b) {
		t.Error("different maps compare equal")
	}
}

// TestMachineHooks checks that every exported field of Machine has a row
// that says which shortcuts rely on it and what Plan.Replay does with it.
func TestMachineHooks(t *testing.T) {
	rows := map[string]hookUse{}
	for _, row := range MachineHooks {
		rows[row.Name] = row.Use
	}
	fields := 0
	for f := range reflect.TypeFor[Machine[int]]().Fields() {
		if !f.IsExported() {
			continue
		}
		fields++
		if use := rows[f.Name] & (inPlan | notInPlan | searchOnly); bits.OnesCount8(uint8(use)) != 1 {
			t.Errorf("%s needs one of inPlan, notInPlan and searchOnly, got %b", f.Name, use)
		}
	}
	if fields != len(rows) || len(rows) != len(MachineHooks) {
		t.Errorf("%d fields and %d rows", fields, len(MachineHooks))
	}
}
func TestVerifyCompactObservers(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		for _, pointerFails := range []bool{false, true} {
			const failure = Violation("observer disagreement")
			m := tableMachine()
			m.Actors = 1
			value := func(tableState) error {
				if !pointerFails {
					return failure
				}
				return nil
			}
			called := false
			view := func(*tableState) error {
				called = true
				if pointerFails {
					return failure
				}
				return nil
			}
			if terminal {
				m.Terminal = value
				m.BindObservers(Observers[tableState]{Terminal: view})
			} else {
				m.Check = value
				m.BindObservers(Observers[tableState]{Check: view})
			}
			for _, opts := range []Options{{Verify: true, Compact: true}, {Verify: true}} {
				called = false
				st, err := m.Explore(opts)
				if st.Complete || !called || !errors.Is(err, failure) {
					t.Errorf("terminal %v, pointer fails %v: %+v %v", terminal, pointerFails, st, err)
				}
			}
			// A copy with replaced callbacks must ignore the old bindings.
			other := m
			other.Check = func(tableState) error { return nil }
			other.Terminal = other.Check
			other.Search(t, Options{Verify: true, Compact: true})
		}
	}
}
