package readerowner

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*schedtest.Scenario)
	}{
		{"Grouped", Grouped},
		{"Nested", Nested},
		{"Gap", Gap},
		{"Stranded", Stranded},
		{"Store", Store},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(tc.setup)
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

func TestCaseReaderOwner(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Grouped)
		if err != nil {
			t.Fatal(err)
		}
		step := func(state schedtest.ModelState, actor, variant int) schedtest.ModelState {
			t.Helper()
			label, n := m.Offer(state, actor)
			if variant >= n {
				t.Fatal(actor, label, variant, n)
			}
			return m.Resume(state, schedtest.Choice{Actor: actor, Label: label, Variant: variant})
		}

		// One reader enters before the release parks and one after.
		s := step(step(m.Initial, 1, 0), 1, 0)
		s = step(s, 0, 0)
		if label, n := m.Offer(s, 0); label != "RWMutex.RUnlock" || n != 2 {
			t.Fatal(label, n)
		}
		s = step(step(s, 2, 0), 2, 0)
		if label, n := m.Offer(s, 0); label != "RWMutex.RUnlock" || n != 3 {
			t.Fatal(label, n)
		}

		// Variants drop readers in actor order, then the anonymous
		// setup reader. Only a reader that lost its lock parks again.
		for variant, dropped := range []int{1, 2, -1} {
			next := step(s, 0, variant)
			for _, reader := range []int{1, 2} {
				label, n := m.Offer(step(next, reader, 0), reader)
				if reader == dropped {
					if label != "RWMutex.RUnlock" || n != 2 {
						t.Fatal(variant, reader, label, n)
					}
				} else if n != 0 {
					t.Fatal(variant, reader, label, n)
				}
			}
		}

		// Exiting with a read lock leaves the count unchanged, but
		// removes the actor from the choices of a parked release.
		m, err = schedtest.Compile(Stranded)
		if err != nil {
			t.Fatal(err)
		}
		s = step(step(m.Initial, 1, 0), 1, 0)
		s = step(s, 2, 0)
		if _, n := m.Offer(s, 2); n != 2 {
			t.Fatal("before exit", n)
		}
		exit, release := m.Access(s, 1), m.Access(s, 2)
		if exit.Unknown || release.Unknown || exit.Write&release.Read == 0 {
			t.Fatal("missing ownership conflict", exit, release)
		}
		s = step(s, 1, 0)
		if _, n := m.Offer(s, 2); n != 1 {
			t.Fatal("after exit", n)
		}
		if _, n := m.Offer(step(s, 2, 0), 2); n != 0 {
			t.Fatal("anonymous release parked again", n)
		}
	})
}
