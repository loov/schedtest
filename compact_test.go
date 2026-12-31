package schedtest

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

type tableState struct {
	Data [512]int
	Sum  int
	Done [10]bool
}

func tableMachine() search.Machine[tableState] {
	offer := func(s *tableState, id int) (string, int) {
		if s.Done[id] {
			return "", 0
		}
		return "add", 1
	}
	apply := func(s *tableState, c Choice) { s.Sum += s.Data[c.Actor]; s.Done[c.Actor] = true }
	m := search.Machine[tableState]{Actors: 10,
		Offer:  func(s tableState, id int) (string, int) { return offer(&s, id) },
		Resume: func(s tableState, c Choice) tableState { apply(&s, c); return s },
		Mutation: &search.Mutation[tableState]{Offer: offer, Apply: apply,
			Bind: func(j *search.Journal, s *tableState) {
				search.TrackPart(j, &s.Data)
				search.TrackPart(j, &s.Sum)
				for i := range s.Done {
					search.TrackPart(j, &s.Done[i])
				}
			},
			Access: func(*tableState, int) search.Access { return search.Access{Read: 1, Write: 2} },
		},
	}
	for i := range m.Initial.Data {
		m.Initial.Data[i] = i + 1
	}
	return m
}

func planBug(t *testing.T, err error) {
	t.Helper()
	if _, ok := errors.AsType[*Failure](err); ok || err == nil || !strings.Contains(err.Error(), "compact plan") {
		t.Fatalf("got %v, want a compact plan error", err)
	}
}
