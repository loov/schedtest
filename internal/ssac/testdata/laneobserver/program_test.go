package laneobserver

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for name, setup := range map[string]func(*st.Scenario){"Direct": Direct, "Callback": Callback, "Sum": Sum} {
		t.Run(name, func(t *testing.T) {
			m, err := (st.ModelConfig{SharedMemory: true}).Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				got, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
				if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}

func TestCaseObserver(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(Callback)
		if err != nil {
			t.Fatal(err)
		}
		read, write := m.Access(m.Initial, 0), m.Access(m.Initial, 1)
		if read.Unknown || write.Unknown || read.Read&write.Write == 0 {
			t.Fatal("missing slot conflict", read, write)
		}
		if m.Representative == nil || !m.Representative(m.Initial, 1) || !m.Representative(m.Initial, 2) {
			t.Fatal("the reader can distinguish the workers")
		}
		// Compile goes straight to the typed machine. Replacing a
		// callback forces the view over public state IDs instead.
		for _, edited := range []bool{false, true} {
			probe := m
			if edited {
				probe.Check = func(st.ModelState) error { return nil }
			}
			for _, opts := range []st.Options{
				{Symmetry: true, Verify: true},
				{Verify: true},
			} {
				if got, err := probe.Explore(opts); err == nil || got.Complete {
					t.Fatal("missing invalid swap", edited, opts, got, err)
				}
			}
			got, err := probe.Explore(st.Options{Symmetry: true})
			if err != nil || !got.Complete || got.States != 13 || got.Steps != 25 || got.SymmetryDropped != "" {
				t.Fatal("ordinary search changed", edited, got, err)
			}
		}
		// Only actor one can enable variant one. A write after the
		// reader parks must leave the number of choices unchanged.
		for _, path := range []string{"1,0,0.1,2", "2,0,1,0"} {
			got, err := m.Explore(st.Options{Schedule: path})
			if err != nil || !got.Replayed || got.Steps != 4 {
				t.Fatal(path, got, err)
			}
		}
		got, err := m.Explore(st.Options{Schedule: "2,0,1,0.1"})
		if err == nil || got.Steps != 3 {
			t.Fatal("late write changed a parked offer", got, err)
		}
	})
}
