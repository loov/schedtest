package structcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestStructShared(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){"Fields": Fields, "Escape": Escape, "Loop": Loop, "Nested": Nested, "Results": Results, "Repeat": Repeat, "Initialized": Initialized, "BranchCalls": BranchCalls, "Records": Records, "RecordClosure": RecordClosure, "RecordLoop": RecordLoop, "ElementArg": ElementArg, "ArrayArg": ArrayArg, "RebindElement": RebindElement, "ReturnElement": ReturnElement, "ReturnPair": ReturnPair, "ReturnClosure": ReturnClosure, "ReturnMoved": ReturnMoved} {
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
