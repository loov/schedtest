package schedtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestFixedLaneAliasSSA(t *testing.T) {
	pkg := loadTestPackage(t, laneDir)
	t.Run("SharedMemory", func(t *testing.T) {
		runTestCommand(t, laneDir, "go", "test", "-count=1", "-run", "^TestSharedAliases$", ".")
	})
	t.Run("RunTest", func(t *testing.T) {
		runTestCommand(t, laneDir, "go", "test", "-count=1", "-run", "^TestCaseAliases$", ".")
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
	indices := loadTestPackage(t, model).Func("TestLanesIndexUses").AnonFuncs
	for name, i := range map[string]int{"SlotByPointer": 31, "SlotByStruct": 34} {
		t.Run(name, func(t *testing.T) { checkFixedLanePartitions(t, model, indices[i], 18, 28, 10, 14) })
	}
}

func checkFixedLanePartitions(t *testing.T, dir string, fn *ssa.Function, states, steps, reduced, edges int) {
	t.Helper()
	body, err := os.ReadFile("internal/ssac/testdata/fixed/lanes.txt")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "lanes.go")
	writeTestFile(t, path, append([]byte("package "+fn.Pkg.Pkg.Name()+"\n"), body...))
	code := fmt.Appendf(fixedWithModel(t, fn), "const statesSSA,stepsSSA,reducedSSA,edgesSSA=%d,%d,%d,%d\nconst dropLiteralSSA=false\n", states, steps, reduced, edges)
	runFixedStudy(t, dir, path, code, true)
}
