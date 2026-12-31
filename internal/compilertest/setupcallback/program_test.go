package setupcallback

import (
	"testing"

	"github.com/loov/schedtest/machine"

	st "github.com/loov/schedtest"
)

func TestCaseCallbacks(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		m, err := st.Compile(Distinct)
		if err != nil {
			t.Fatal(err)
		}
		checkWidths(t, m, 4, 3)
		m, err = st.Compile(Captured)
		if err != nil {
			t.Fatal(err)
		}
		checkWidths(t, m, 4)
		m, err = st.Compile(CapturedLoop)
		if err != nil {
			t.Fatal(err)
		}
		checkWidths(t, m, 2, 3)
	})
}

func checkWidths[S comparable](t *testing.T, m machine.Machine[S], widths ...int) {
	t.Helper()
	for actor, width := range widths {
		label, n := m.Offer(m.Initial, actor)
		if n != 1 {
			t.Fatal(actor, label, n)
		}
		state := m.Resume(m.Initial, st.Choice{Actor: actor, Label: label})
		if label, n := m.Offer(state, actor); label != "pick" || n != width {
			t.Fatal(actor, label, n)
		}
	}
}

func TestShared(t *testing.T) {
	for name, setup := range map[string]func(*st.Scenario){
		"Captured": Captured, "CapturedLoop": CapturedLoop, "PollTwice": PollTwice,
	} {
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
