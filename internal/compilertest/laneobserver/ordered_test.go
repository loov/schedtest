package laneobserver

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestCaseOrderedRead(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(OrderedRead)
		if err != nil {
			t.Fatal(err)
		}
		read := m.Access(m.Initial, 0)
		for i := 1; i < m.Actors; i++ {
			write := m.Access(m.Initial, i)
			if read.Unknown || write.Unknown || read.Read&write.Write == 0 {
				t.Fatal("missing row conflict", i, read, write)
			}
			if !m.Representative(m.Initial, i) {
				t.Fatal("missing worker", i)
			}
		}

		// Only the first worker scheduled contributes to the saved
		// result. The remaining two run while the reader is paused.
		for _, path := range []string{"1,0,2,3,0,0.4", "2,0,3,1,0,0.2", "3,0,1,2,0,0.1"} {
			got, err := m.Explore(schedtest.Options{Schedule: path})
			if err != nil || !got.Replayed || got.Steps != 6 {
				t.Fatal(path, got, err)
			}
		}
		got, err := m.Explore(schedtest.Options{Schedule: "3,0,1,2,0,0.2"})
		if err == nil || got.Steps != 5 {
			t.Fatal("late writes changed the saved result", got, err)
		}
	})
}
