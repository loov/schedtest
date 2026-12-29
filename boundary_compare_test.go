package schedtest

import (
	"errors"
	"strings"
	"testing"
)

type comparisonState struct {
	values [2]int
	done   bool
}

// Two writes can produce the right result and still leave a wrong
// journal entry. Check both the successor and the tracked updates.
func comparisonMachine() Machine[comparisonState] {
	offer := func(s comparisonState, actor int) (string, int) {
		if s.done {
			return "", 0
		}
		return "write", 2
	}
	resume := func(s comparisonState, c Choice) comparisonState {
		s.values = [2]int{1, 2 + c.Variant}
		s.done = true
		return s
	}
	return Machine[comparisonState]{
		Actors: 1, Offer: offer, Resume: resume,
		Check:    func(comparisonState) error { return nil },
		Terminal: func(comparisonState) error { return nil },
		Mutation: &Mutation[comparisonState]{
			Bind: func(j *Journal, s *comparisonState) {
				TrackArray(j, s.values[:])
				TrackPart(j, &s.done)
			},
			Offer:  func(s *comparisonState, actor int) (string, int) { return offer(*s, actor) },
			Access: func(*comparisonState, int) Access { return Access{Write: 1} },
			ApplyTracked: func(s *comparisonState, c Choice, j *Journal) {
				*s = resume(*s, c)
				j.Touch(0, 0)
				j.Touch(0, 1)
			},
		},
	}
}

// Supply an independent full copy of each prefix, just as indexTypedSnapshots
// does in the child. Resuming the same step twice must check it twice.
func comparisonView(src Machine[comparisonState]) (Machine[ModelState], error) {
	states := []comparisonState{src.Initial}
	load := func(id ModelState) comparisonState { return states[id] }
	m := Machine[ModelState]{
		Actors: 1,
		Offer:  func(id ModelState, a int) (string, int) { return src.Offer(load(id), a) },
		Resume: func(id ModelState, c Choice) ModelState {
			states = append(states, src.Resume(load(id), c))
			return ModelState(len(states) - 1)
		},
		Check:        func(id ModelState) error { return src.Check(load(id)) },
		Terminal:     func(id ModelState) error { return src.Terminal(load(id)) },
		StorageBytes: func() int64 { return int64(len(states)) },
	}
	err := bindComparison(&m, src, load)
	return m, err
}

func TestCompiledComparison(t *testing.T) {
	for _, name := range []string{"value", "mask", "touch", "rollback", "readiness", "check", "terminal", "panic", "panicType"} {
		t.Run(name, func(t *testing.T) {
			src := comparisonMachine()
			op := src.Mutation
			apply := op.ApplyTracked
			switch name {
			case "value":
				op.ApplyTracked = func(s *comparisonState, c Choice, j *Journal) { apply(s, c, j); s.values[0]++ }
			case "mask":
				op.Access = func(*comparisonState, int) Access { return Access{} }
			case "touch":
				op.ApplyTracked = func(s *comparisonState, c Choice, j *Journal) { *s = src.Resume(*s, c); j.Touch(0, 0) }
			case "rollback":
				op.Bind = func(j *Journal, s *comparisonState) { TrackArray(j, s.values[:]); TrackPart(j, new(bool)) }
			case "readiness":
				op.Offer = func(*comparisonState, int) (string, int) { return "write", 2 }
			case "check":
				src.BindObservers(Observers[comparisonState]{Check: func(*comparisonState) error { return Violation("lost update") }})
			case "terminal":
				src.BindObservers(Observers[comparisonState]{Terminal: func(*comparisonState) error { return Deadlock(0) }})
			case "panic":
				op.ApplyTracked = func(*comparisonState, Choice, *Journal) { panic("mutation") }
			case "panicType":
				src.Resume = func(comparisonState, Choice) comparisonState { panic(42) }
				op.ApplyTracked = func(*comparisonState, Choice, *Journal) { panic(int64(42)) }
			}
			m, err := comparisonView(src)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(Options{})
			if v, ok := errors.AsType[Violation](err); !ok || !strings.HasPrefix(string(v), "reference mismatch:") {
				t.Fatalf("missed disagreement: %v", err)
			}
		})
	}
}

func TestCompiledComparisonRevisit(t *testing.T) {
	src := comparisonMachine()
	apply := src.Mutation.ApplyTracked
	var calls int
	src.Mutation.ApplyTracked = func(s *comparisonState, c Choice, j *Journal) {
		apply(s, c, j)
		calls++
		if calls == 2 {
			s.values[0]++
		}
	}
	m, err := comparisonView(src)
	if err != nil {
		t.Fatal(err)
	}
	first := m.Resume(0, Choice{})
	second := m.Resume(0, Choice{})
	third := m.Resume(0, Choice{})
	if m.Check(first) != nil || m.Check(second) == nil || m.Check(third) != nil {
		t.Fatalf("checks: %v %v %v", m.Check(first), m.Check(second), m.Check(third))
	}
}

func TestCompiledComparisonSetup(t *testing.T) {
	src := comparisonMachine()
	src.Mutation.Offer = func(*comparisonState, int) (string, int) { return "", 0 }
	if _, err := comparisonView(src); err == nil {
		t.Fatal("accepted different initial offers")
	}
	src.Mutation = nil
	if _, err := comparisonView(src); err == nil {
		t.Fatal("accepted missing peer")
	}
}

func TestCompiledComparisonConcurrent(t *testing.T) {
	m, err := comparisonView(comparisonMachine())
	if err != nil {
		t.Fatal(err)
	}
	for variant := range 2 {
		t.Run("variant", func(t *testing.T) {
			t.Parallel()
			for range 10 {
				before := m.StorageBytes()
				id := m.Resume(0, Choice{Variant: variant})
				if err := m.Check(id); err != nil {
					t.Fatal(err)
				}
				if err := m.Terminal(id); err != nil {
					t.Fatal(err)
				}
				if m.StorageBytes() <= before {
					t.Fatal("missing snapshot")
				}
			}
		})
	}
}

func TestCompiledComparisonMatchingPanic(t *testing.T) {
	src := comparisonMachine()
	const want = misuse("invalid count")
	src.Resume = func(comparisonState, Choice) comparisonState { panic(want) }
	src.Mutation.ApplyTracked = func(*comparisonState, Choice, *Journal) { panic(want) }
	m, err := comparisonView(src)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if got := recover(); got != want {
			t.Fatalf("got panic %#v, want %#v", got, want)
		}
	}()
	m.Resume(0, Choice{})
}
