package laneobserver

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestCaseRange(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(CountZero)
		if err != nil {
			t.Fatal(err)
		}
		read := m.Access(m.Initial, 0)
		for i := 1; i < m.Actors; i++ {
			write := m.Access(m.Initial, i)
			if read.Unknown || write.Unknown || read.Read&write.Write == 0 {
				t.Fatal("missing row conflict", i, read, write)
			}
		}
		// Both rows are zero at the first offer. The two updates cannot
		// retroactively change the number of choices.
		got, err := m.Explore(schedtest.Options{Schedule: "0,1,2,0.2"})
		if err != nil || !got.Replayed || got.Steps != 4 {
			t.Fatal(got, err)
		}
	})
}
