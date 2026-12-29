package schedtest

import (
	"strings"
	"testing"
)

func TestFixedStruct(t *testing.T) {
	t.Run("SharedMemory", func(t *testing.T) {
		runGoTests(t, structDir, "TestStructShared")
	})
	pkg := fixturePackage(structDir)
	t.Run("Fields", func(t *testing.T) { checkFixedGraph(t, structDir, pkg(t).Func("Fields"), 14, 20, 7, 8) })
	t.Run("Loop", func(t *testing.T) { checkFixedGraph(t, structDir, pkg(t).Func("Loop"), 3, 3, 1, 1) })
	t.Run("Counter", func(t *testing.T) {
		const dir = "examples/basic"
		checkFixedGraph(t, dir, fixtureSetup(t, loadTestPackage(t, dir).Func("TestCounter"), ""), 8, 12, 5, 6)
	})
	t.Run("Pause", func(t *testing.T) {
		checkFixedGraph(t, fixedDir, loadTestPackage(t, fixedDir).Func("Pause"), 2, 2, 1, 1)
	})
	t.Run("Nested", func(t *testing.T) { checkFixedGraph(t, structDir, pkg(t).Func("Nested"), 38, 52, 15, 16) })
	t.Run("Results", func(t *testing.T) { checkFixedGraph(t, structDir, pkg(t).Func("Results"), 11, 11, 2, 2) })
	t.Run("Repeat", func(t *testing.T) { checkFixedGraph(t, structDir, pkg(t).Func("Repeat"), 3, 3, 1, 1) })
	t.Run("Initialized", func(t *testing.T) { checkFixedGraph(t, structDir, pkg(t).Func("Initialized"), 1, 1, 1, 1) })
	t.Run("AliasMethod", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestAliasMethod"), ""), 1, 1, 1, 1)
	})
	t.Run("Escape", func(t *testing.T) { checkFixedGraph(t, structDir, pkg(t).Func("Escape"), 2, 2, 1, 1) })
	for _, name := range []string{"Copy", "ArrayCopy", "WrongLock", "Mutable", "Contract", "Ordered", "Recursive", "Other", "Closure", "Budget"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedCellResults(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"FreshCells", 8, 9, 2, 2},
		{"CellPair", 6, 9, 4, 4},
		{"PublishCell", 19, 28, 11, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			checkFixedGraph(t, structDir, fn, tc.states, tc.steps, tc.runs, tc.all)
			if tc.name == "FreshCells" || tc.name == "PublishCell" {
				code := frameCode(t, fn, pkg.Func("freshCell"))
				checkCompiledGraph(t, structDir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			}
		})
	}
	if _, err := compileFixedSetup(pkg.Func("RepeatedCell")); err == nil || !strings.Contains(err.Error(), "cells_test.go:") || !strings.Contains(err.Error(), "unsupported operation in loop") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
}

func TestFixedElementArg(t *testing.T) {
	pkg := fixturePackage(structDir)
	t.Run("Slice", func(t *testing.T) { checkFixedGraph(t, structDir, pkg(t).Func("ElementArg"), 12, 13, 4, 4) })
	t.Run("Array", func(t *testing.T) { checkFixedGraph(t, structDir, pkg(t).Func("ArrayArg"), 3, 3, 2, 2) })
	t.Run("Escape", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg(t).Func("NilElementResult")); err == nil || !strings.Contains(err.Error(), "element.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("Protected", func(t *testing.T) {
		fn := fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestProtectedMemory"), "")
		checkFixedGraph(t, modelDir, fn, 8, 12, 5, 6)
	})
}

func TestFixedRebindElement(t *testing.T) {
	checkFixedGraph(t, structDir, loadTestPackage(t, structDir).Func("RebindElement"), 8, 8, 3, 3)
}

func TestFixedElementBoundary(t *testing.T) {
	// Run the SharedMemory reference before trapping legacy dispatch
	// in both go test builds that exercise Run.
	runGoTests(t, structDir, "TestStructShared", "TestPublishedShared")
	setTestOverlay(t, map[string]string{})
	out := runGoTests(t, structDir, "TestCaseArguments", "TestPublishedElements", "TestViewCallbacks")
	if strings.Count(out, "schedtest: compiled scenarios") != 3 {
		t.Fatal(out)
	}
}

func TestFixedElementResults(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"EscapeElementArg", 1, 1, 1, 1},
		{"GuardedIndex", 2, 2, 1, 1},
		{"ReturnElement", 3, 4, 2, 2},
		{"ReturnPair", 12, 13, 4, 4},
		{"ReturnMoved", 23, 36, 14, 20},
		{"ReturnClosure", 2, 2, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, structDir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
}

func TestFixedIndexFaults(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, name := range []string{"BadSliceIndex", "BadArrayIndex", "BadUnsignedIndex", "BadReboundIndex", "BadStride"} {
		t.Run(name, func(t *testing.T) {
			compareFixedFixture(t, structDir, "_checks/frame_fault.go", fixedWithModel(t, pkg(t).Func(name)), pkg(t).Func(name))
		})
	}
}

func TestFixedDeferredIndex(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	checkFaultArms(t, structDir, pkg.Func("DeferredIndex"), 1, "s.W1")
	checkFixedGraph(t, structDir, pkg.Func("BoundedIndex"), 4, 4, 2, 2)
}

func TestFixedNamedInteger(t *testing.T) {
	const dir = "internal/ssac/testdata/amount"
	pkg := loadTestPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Credits"), 2, 2, 1, 1)
	checkFixedGraph(t, dir, pkg.Func("Select"), 11, 16, 7, 8)
	checkFixedGraph(t, dir, pkg.Func("Charges"), 3, 3, 2, 2)
	for _, name := range []string{"NonScalar", "CompareRows", "Moving", "Aborted"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
			t.Fatal(name, err)
		}
	}
}
