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
	copy := m
	copy.Check = check(2)
	copy.Terminal = check(2)
	copy.Delay = func(int) time.Duration { return 0 }
	copy.Representative = func(int, int) bool { return false }
	v = copy.observers()
	s = 2
	if v.Check(&s) != nil || v.Terminal(&s) != nil || v.Delay(&s) != 0 || v.Representative(&s, 0) || calls != 4 {
		t.Fatal("observer shadowed a replacement")
	}
	copy.Check, copy.Terminal, copy.Delay, copy.Representative = nil, nil, nil, nil
	v = copy.observers()
	if v.Check != nil || v.Terminal != nil || v.Delay != nil || v.Representative != nil {
		t.Fatal("observer survived a cleared callback")
	}
	s = 1
	if m.observers().Check(&s) != nil || calls != 5 {
		t.Fatal("copy changed original machine")
	}
}
