package schedtest

import (
	"strings"
	"testing"
)

func TestVerifyReductions(t *testing.T) {
	type state struct{ Done, Last int }
	m := Machine[state]{
		Actors: 2,
		Offer: func(s state, i int) (string, int) {
			if s.Done&(1<<i) == 0 {
				return "write", 1
			}
			return "", 0
		},
		Resume: func(s state, c Choice) state { return state{s.Done | 1<<c.Actor, c.Actor} },
		Access: func(s state, i int) Access { return Access{} },
	}
	if _, err := m.Explore(Options{Verify: true}); err == nil || !strings.Contains(err.Error(), "partial order") {
		t.Fatal(err)
	}
	m.Access = func(s state, i int) Access { return Access{Write: 1} }
	if st, err := m.Explore(Options{Verify: true}); err != nil || !st.Complete {
		t.Fatal(st, err)
	}
	m.Check = func(s state) error {
		if s.Done == 3 && s.Last == 0 {
			return Violation("lost order")
		}
		return nil
	}
	m.Access = func(s state, i int) Access { return Access{} }
	if _, err := m.Explore(Options{Verify: true}); err == nil || !strings.Contains(err.Error(), "lost order") {
		t.Fatal(err)
	}
}

func TestVerifyDistinctFailure(t *testing.T) {
	m := tableMachine()
	m.Check = func(s tableState) error { return Violation("check") }
	m.Mutation.Apply = func(*tableState, Choice) { panic("other") }
	if _, err := m.Explore(Options{Verify: true}); err == nil || !strings.Contains(err.Error(), "other") {
		t.Fatal(err)
	}
}
