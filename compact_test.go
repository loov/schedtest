package schedtest

import (
	"slices"
	"testing"
)

// Each actor contributes a value from a large, read-only table.
type tableState struct {
	Data [512]int
	Sum  int
	Done [10]bool
}

func tableMachine() Machine[tableState] {
	offer := func(s *tableState, id int) (string, int) {
		if s.Done[id] {
			return "", 0
		}
		return "add", 1
	}
	apply := func(s *tableState, c Choice) { s.Sum += s.Data[c.Actor]; s.Done[c.Actor] = true }
	m := Machine[tableState]{Actors: 10,
		Offer:  func(s tableState, id int) (string, int) { return offer(&s, id) },
		Resume: func(s tableState, c Choice) tableState { apply(&s, c); return s },
		Mutation: &Mutation[tableState]{Offer: offer, Apply: apply,
			Bind: func(j *Journal, s *tableState) {
				TrackPart(j, &s.Data)
				TrackPart(j, &s.Sum)
				for i := range s.Done {
					TrackPart(j, &s.Done[i])
				}
			},
			Access: func(*tableState, int) Access { return Access{Read: 1, Write: 2} },
		},
	}
	for i := range m.Initial.Data {
		m.Initial.Data[i] = i + 1
	}
	return m
}

func TestLargeWorld(t *testing.T) {
	m := tableMachine()
	var values []int
	m.Check = func(s tableState) error { values = append(values, s.Sum); return nil }
	want := m.Search(t, Options{})
	sums := values
	values = nil
	got := m.Search(t, Options{Compact: true})
	if got != want || got.States != 1023 || got.Steps != 5120 || !slices.Equal(sums, values) {
		t.Fatal(got, want)
	}
}

func BenchmarkTable(b *testing.B) {
	m := tableMachine()
	for _, name := range []string{"copy", "compact"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				m.Search(b, Options{Compact: name == "compact", ExpectedStates: 1023})
			}
		})
	}
}

func TestAuditUndeclaredWrite(t *testing.T) {
	m := tableMachine()
	m.Mutation.Access = func(*tableState, int) Access { return Access{} }
	if _, err := m.Explore(Options{Compact: true, Audit: true}); err == nil {
		t.Fatal("missed undeclared Sum write")
	}
}

func TestIndexedJournal(t *testing.T) {
	m := tableMachine()
	m.Actors = 5
	m.Mutation.Bind = func(j *Journal, s *tableState) {
		TrackArray(j, s.Data[:])
		TrackPart(j, &s.Sum)
		for i := range m.Actors {
			TrackPart(j, &s.Done[i])
		}
	}
	m.Mutation.Access = func(*tableState, int) Access { return Access{Write: 1} }
	m.Mutation.Apply = func(s *tableState, c Choice) { s.Data[c.Actor]++; s.Data[511] -= c.Actor; s.Done[c.Actor] = true }
	m.Mutation.ApplyTracked = func(s *tableState, c Choice, j *Journal) {
		j.Touch(0, c.Actor)
		j.Touch(0, 511)
		m.Mutation.Apply(s, c)
	}
	m.Resume = func(s tableState, c Choice) tableState { m.Mutation.Apply(&s, c); return s }
	want := m.Search(t, Options{})
	if st := m.Search(t, Options{Compact: true, Audit: true}); st != want {
		t.Fatal(st, want)
	}
}

func TestAuditOmittedChoice(t *testing.T) {
	m := tableMachine()
	m.Mutation.Offer = func(*tableState, int) (string, int) { return "", 0 }
	if _, err := m.Explore(Options{Compact: true, Audit: true}); err == nil {
		t.Fatal("missed an enabled step")
	}
}
