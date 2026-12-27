package boundary_test

import (
	"sync"
	"testing"

	st "github.com/loov/schedtest"
)

func TestCaseTryLockAnalysis(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(func(s *st.Scenario) {
			var mu sync.RWMutex
			for i := range 1 {
				if i != 0 {
					s.Go("skipped", func(*st.Actor) { mu.TryLock() })
				}
			}
			s.Go("holder", func(*st.Actor) { mu.Lock(); mu.Unlock() })
		})
		if err != nil {
			t.Fatal(err)
		}
		state := m.Initial
		for _, want := range []string{"holder", "RWMutex.Lock", "RWMutex.writer", "RWMutex.Unlock", "RWMutex.writer"} {
			label, count := m.Offer(state, 0)
			if label != want || count != 1 {
				t.Fatalf("got %q with %d variants, want %q with one", label, count, want)
			}
			state = m.Resume(state, st.Choice{Actor: 0, Label: label})
		}
		if label, count := m.Offer(state, 0); count != 0 {
			t.Fatal(label, count)
		}
	})
}
