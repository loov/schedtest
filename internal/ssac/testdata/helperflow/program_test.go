package helperflow

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for name, setup := range map[string]func(*st.Scenario){"Loop": Loop, "Repeated": Repeated, "Lanes": Lanes} {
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

func TestCaseWidth(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, n := range []int{0, 3} {
			m, err := st.CompileCase(n, Width)
			if err != nil {
				t.Fatal(err)
			}
			got, err := m.Explore(st.Options{Exhaustive: true})
			if err != nil || !got.Complete || got.Runs != max(n, 1) {
				t.Fatal(n, got, err)
			}
		}
	})
}
