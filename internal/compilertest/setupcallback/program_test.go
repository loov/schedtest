package setupcallback

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestCaseCallbacks(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Distinct)
		if err != nil {
			t.Fatal(err)
		}
		checkWidths(t, m, 4, 3)
		m, err = schedtest.Compile(Captured)
		if err != nil {
			t.Fatal(err)
		}
		checkWidths(t, m, 4)
		m, err = schedtest.Compile(CapturedLoop)
		if err != nil {
			t.Fatal(err)
		}
		checkWidths(t, m, 2, 3)
	})
}

func checkWidths(t *testing.T, m schedtest.Compiled, widths ...int) {
	t.Helper()
	for actor, width := range widths {
		label, n := m.Offer(m.Initial, actor)
		if n != 1 {
			t.Fatal(actor, label, n)
		}
		state := m.Resume(m.Initial, schedtest.Choice{Actor: actor, Label: label})
		if label, n := m.Offer(state, actor); label != "pick" || n != width {
			t.Fatal(actor, label, n)
		}
	}
}

func TestShared(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"Captured": Captured, "CapturedLoop": CapturedLoop, "PollTwice": PollTwice,
	} {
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
