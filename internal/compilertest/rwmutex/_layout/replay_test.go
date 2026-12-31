package rwmutex

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func blocked[S comparable](t *testing.T, m schedtest.Machine[S], opts schedtest.Options) *schedtest.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || f.Cause != schedtest.Deadlock(0) {
		t.Fatal(opts, err)
	}
	return f
}

func TestRecursiveReadDeadlock(t *testing.T) {
	m := snapshot_Recursive_machineSSA()
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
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
	if _, err := m.Explore(schedtest.Options{Schedule: "0,0,1,0,0,1"}); err != nil {
		t.Fatal(err)
	}
	blocked(t, m, schedtest.Options{Schedule: "0,0,1,1,0"})
}

func TestRecursiveReadReplay(t *testing.T) {
	m := snapshot_Recursive_machineSSA()
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}, {SharedMemory: true}} {
		ref, err := schedtest.ManagedFixture(cfg, Recursive)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range []*schedtest.Failure{blocked(t, m, schedtest.Options{}), blocked(t, ref, schedtest.Options{})} {
			for _, path := range [][]schedtest.Choice{f.Path, f.Reproducer()} {
				opts := schedtest.Options{Schedule: schedtest.Schedule(path)}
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
	m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(SharedField)
	if err != nil {
		t.Fatal(err)
	}
	s := m.Initial
	var events []schedtest.Event
	for _, id := range []int{0, 0, 2, 2, 0, 0, 0, 2, 2, 2} {
		label, n := m.Offer(s, id)
		if n != 1 {
			t.Fatal(id, label, n, events)
		}
		c := schedtest.Choice{Actor: id, Label: label}
		events = append(events, schedtest.Event{Step: len(events) + 1, Choice: c})
		s = m.Resume(s, c)
	}
	schedtest.ReplayFixtureHistory(m, events)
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
