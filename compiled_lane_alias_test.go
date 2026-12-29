package schedtest

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestFixedLaneAlias(t *testing.T) {
	pkg := loadTestPackage(t, laneDir)
	t.Run("SharedMemory", func(t *testing.T) {
		runGoTests(t, laneDir, "TestSharedAliases")
	})
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, laneDir, "TestCaseAliases")
	})
	for _, name := range []string{"ChangedIndex", "ChangedField", "ExposedField", "EscapingField", "WrongElement", "SideEffect", "LoopIndex", "ClosedIndex", "BeforeIndex", "AfterCopy"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "alias.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	for _, name := range []string{"IndirectIndex", "CopiedSlot"} {
		t.Run(name, func(t *testing.T) { checkFixedLanePartitions(t, laneDir, pkg.Func(name), 35, 60, 20, 30) })
	}
	const model = "internal/modeltest"
	modelPkg := fixturePackage(model)
	for name, row := range map[string]string{"SlotByPointer": "slot by pointer", "SlotByStruct": "slot by struct"} {
		t.Run(name, func(t *testing.T) {
			checkFixedLanePartitions(t, model, fixtureSetup(t, modelPkg(t).Func("TestLanesIndexUses"), row), 18, 28, 10, 14)
		})
	}
}

func checkFixedLanePartitions(t *testing.T, dir string, fn *ssa.Function, states, steps, reduced, edges int) {
	t.Helper()
	checkLaneGraph(t, dir, fn, states, steps, reduced, edges, -1, false, true)
}

func checkLaneGraph(t *testing.T, dir string, fn *ssa.Function, states, steps, reduced, edges, swap int, drop, compare bool) {
	t.Helper()
	params := fmt.Sprintf("States:%d,Steps:%d,Reduced:%d,Edges:%d,RejectedSwap:%d,DropLiteral:%t,SwapIndex:st.RejectedSwap,EntryLabel:st.EntryLabel", states, steps, reduced, edges, swap, drop)
	runMachineChecks(t, dir, fn, fixedWithModel(t, fn), "Lanes", "machineSSA", params, compare)
}

func checkLaneReplay(t *testing.T, dir string, fn *ssa.Function, passing []string, schedules ...string) {
	t.Helper()
	params := fmt.Sprintf("Passing:%#v,Schedules:%#v", passing, schedules)
	runMachineChecks(t, dir, fn, fixedWithModel(t, fn), "Replay", "machineSSA", params, true)
}
