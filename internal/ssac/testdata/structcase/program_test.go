package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestStructShared(t *testing.T) {
	for name, setup := range map[string]func(*st.Scenario){"Fields": Fields, "Escape": Escape, "Loop": Loop, "Nested": Nested, "Results": Results, "Repeat": Repeat, "Initialized": Initialized, "BranchCalls": BranchCalls, "Records": Records, "RecordClosure": RecordClosure, "RecordLoop": RecordLoop, "ElementArg": ElementArg, "ArrayArg": ArrayArg, "RebindElement": RebindElement, "ReturnElement": ReturnElement, "ReturnPair": ReturnPair, "ReturnClosure": ReturnClosure, "ReturnMoved": ReturnMoved} {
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
