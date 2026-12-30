package rwmutex

import (
	"errors"
	"slices"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func blocked[S comparable](t *testing.T, m st.Machine[S], opts st.Options) *st.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*st.Failure](err)
	if !ok || f.Cause != st.Deadlock(0) {
		t.Fatal(opts, err)
	}
	return f
}

func TestRecursiveReadDeadlock(t *testing.T) {
	m := snapshot_Recursive_machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		f := blocked(t, m, opts)
		s := m.Initial
		for _, c := range f.Path {
			s = m.Resume(s, c)
		}
		for i := range m.Actors {
			if _, n := m.Offer(s, i); n != 0 {
				t.Fatal(f.Path, i, n)
			}
		}
		if m.Terminal(s) != f.Cause {
			t.Fatal(f.Path, s)
		}
	}
	// The writer arrives while the first read lock is held. The reader
	// can take its second lock until the writer announces itself.
	if _, err := m.Explore(st.Options{Schedule: "0,0,1,0,0,1"}); err != nil {
		t.Fatal(err)
	}
	blocked(t, m, st.Options{Schedule: "0,0,1,1,0"})
}

func TestRecursiveReadReplay(t *testing.T) {
	m := snapshot_Recursive_machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
		ref, err := st.ManagedFixture(cfg, Recursive)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range []*st.Failure{blocked(t, m, st.Options{}), blocked(t, ref, st.Options{})} {
			for _, path := range [][]st.Choice{f.Path, f.Reproducer()} {
				opts := st.Options{Schedule: st.Schedule(path)}
				a := blocked(t, m, opts)
				b := blocked(t, ref, opts)
				if !slices.Equal(path, a.Path) || !slices.Equal(path, b.Path) {
					t.Fatal(cfg, path, a.Path, b.Path)
				}
			}
		}
	}
}

func TestSharedFieldHistory(t *testing.T) {
	m, err := (st.ModelConfig{SharedMemory: true}).Compile(SharedField)
	if err != nil {
		t.Fatal(err)
	}
	s := m.Initial
	var events []st.Event
	for _, id := range []int{0, 0, 2, 2, 0, 0, 0, 2, 2, 2} {
		label, n := m.Offer(s, id)
		if n != 1 {
			t.Fatal(id, label, n, events)
		}
		c := st.Choice{Actor: id, Label: label}
		events = append(events, st.Event{Step: len(events) + 1, Choice: c})
		s = m.Resume(s, c)
	}
	st.ReplayFixtureHistory(m, events)
	// The first attempt merely announces the writer. Only the
	// second one acquires the lock after the reader exits.
	for i, want := range map[int]string{2: "rlock state.mu@", 7: "runlock state.mu@", 8: "lock state.mu@", 10: "unlock state.mu@"} {
		if !slices.ContainsFunc(events[i-1].Sync, func(note string) bool { return strings.HasPrefix(note, want) }) {
			t.Fatal(i, want, events)
		}
	}
	if len(events[3].Sync) != 0 || !slices.Contains(events[7].Causes, 7) {
		t.Fatal(events)
	}
}
