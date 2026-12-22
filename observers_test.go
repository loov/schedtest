package schedtest

import (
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
// any exported field that a search reads, including Access and Mutation.
func TestSymmetricWalkOverrides(t *testing.T) {
	m := Machine[int]{Actors: 2, Offer: func(int, int) (string, int) { return "", 0 }}
	m.bindSymmetricWalk(func() Machine[int] { return Machine[int]{Actors: 99} })
	if m.walkFactory(m).Actors != 99 {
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
		if current.walkFactory(current).Actors == 99 {
			t.Error(name)
		}
	}
	// These only describe a failure that the walk already found.
	reported := m
	reported.Site = func(int, int) string { return "" }
	reported.Changes = func(int, int) []Change { return nil }
	reported.History = func([]Event) []WaitEdge { return nil }
	if reported.walkFactory(reported).Actors != 99 {
		t.Error("a machine with other reports lost the fresh walk")
	}
}

// TestSameExportedKinds compares fields of every kind without panicking, so
// a new Machine field cannot break the symmetric walk. Maps compare by
// identity, and values that cannot be compared count as changed.
func TestSameExportedKinds(t *testing.T) {
	type fields struct {
		Map    map[int]int
		Nested struct{ S []int }
		Any    any
	}
	a := fields{Map: map[int]int{}, Any: []int{}}
	if sameExported(a, a) {
		t.Error("uncomparable fields compare equal")
	}
	type maps struct{ Map map[int]int }
	if !sameExported(maps{a.Map}, maps{a.Map}) {
		t.Error("a map differs from itself")
	}
	if sameExported(maps{a.Map}, maps{map[int]int{}}) {
		t.Error("different maps compare equal")
	}
}
