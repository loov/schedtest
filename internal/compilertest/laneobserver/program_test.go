package laneobserver

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

func TestShared(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){"Direct": Direct, "Callback": Callback, "Sum": Sum} {
		t.Run(name, func(t *testing.T) {
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				got, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
				if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}

func TestCaseObserver(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := fixturetest.CompileSwap(Callback, 1)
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
		// A replacement Check can tell the workers apart. Verify
		// still tests the swap, but ordinary search must visit every
		// state and report that it dropped symmetry.
		for _, edited := range []bool{false, true} {
			probe := m
			checks := 0
			if edited {
				probe.Check = func(schedtest.ModelState) error { checks++; return nil }
			}
			for _, opts := range []schedtest.Options{
				{Symmetry: true, Verify: true},
				{Verify: true},
			} {
				if got, err := probe.Explore(opts); err == nil || got.Complete {
					t.Fatal("missing invalid swap", edited, opts, got, err)
				}
			}
			checks = 0
			got, err := probe.Explore(schedtest.Options{Symmetry: true})
			if err != nil || !got.Complete || got.States != 13 || got.Steps != 25 || (got.SymmetryDropped != "") != edited {
				t.Fatal("ordinary search changed", edited, got, err)
			}
			if edited && checks != got.Steps {
				t.Fatal("replacement Check called", checks, "times in", got.Steps, "steps")
			}
		}
		// Only actor one can enable variant one. A write after the
		// reader parks must leave the number of choices unchanged.
		for _, path := range []string{"1,0,0.1,2", "2,0,1,0"} {
			got, err := m.Explore(schedtest.Options{Schedule: path})
			if err != nil || !got.Replayed || got.Steps != 4 {
				t.Fatal(path, got, err)
			}
		}
		got, err := m.Explore(schedtest.Options{Schedule: "2,0,1,0.1"})
		if err == nil || got.Steps != 3 {
			t.Fatal("late write changed a parked offer", got, err)
		}
	})
}
