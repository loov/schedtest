package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestFixedWaitGroup(t *testing.T) {
	const dir = "internal/ssac/testdata/waitgroup"
	pkg := loadTestPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, dir, "TestShared") })
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Retry", 37, 72, 36, 164},
		{"Join", 20, 40, 21, 60},
		{"Order", 7, 9, 3, 3},
		{"Zero", 3, 3, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all) })
	}
	t.Run("Blocked", func(t *testing.T) {
		compareFixedFixture(t, dir, "_checks/waitgroup.go", fixedWithModel(t, pkg.Func("Blocked")), pkg.Func("Blocked"))
	})
	t.Run("BlockedGroups", func(t *testing.T) {
		compareFixedFixture(t, dir, "_checks/blocked_groups.go", fixedWithModel(t, pkg.Func("BlockedGroups")), pkg.Func("BlockedGroups"))
	})
	for _, name := range []string{"LoopDefer", "NoProgress", "Spin", "Extra", "Duplicate", "Underflow", "Overflow", "Add", "Indirect", "Repeated", "DeferredWait"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedWaitGroupModel(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	t.Run("Dependencies", func(t *testing.T) {
		checkFixedGraph(t, dir, fixtureSetup(t, pkg.Func("TestDependencies"), "wait"), 4, 5, 2, 2)
	})
	t.Run("LostUpdate", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("lostUpdate"), 8, 13, 6, 6) })

	// These setups block with the default model. The original replacement
	// tests supply a different implementation of Done that subtracts two.
	for _, tc := range []struct {
		name, test string
		row        string
		remaining  int
	}{
		{"Direct", "TestReplacedOperation", "call", 1},
		{"Deferred", "TestReplacedOperation", "defer", 1},
		{"WaitReason", "TestWaitReason", "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := fixtureSetup(t, pkg.Func(tc.test), tc.row)
			code := fixedWithModel(t, fn)
			code = fmt.Appendf(code, "\nconst remainingSSA = %d\n", tc.remaining)
			compareFixedFixture(t, dir, "_checks/wait_counts.go", code, fn)
		})
	}
}
