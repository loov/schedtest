package schedtest

import "testing"

func TestActorIdentity(t *testing.T) {
	p := &program{actorIDs: make(map[actorKey]uint32)}
	actors := []thread{
		{}, {frameID: 1}, {frameID: 1, mutex: 17}, {frameID: 1, cond: 17},
		{frameID: 1, signal: 17}, {frameID: 1, join: 17}, {frameID: 2, mutex: 17},
	}
	for i := range actors {
		if got := p.actorID(&actors[i]); int(got) != i {
			t.Fatalf("actor %d merged with %d", i, got)
		}
	}
	// A notification changes cond but keeps the saved stack.
	waiting := actors[3]
	waiting.cond = 0
	if got := p.actorID(&waiting); got != 1 || p.savedActors[3].cond != 17 {
		t.Fatal(got)
	}
}
