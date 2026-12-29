package schedtest

import (
	"strings"
	"testing"
)

func TestFixedStruct(t *testing.T) {
	pkg := fixturePackage(structDir)
	t.Run("Counter", func(t *testing.T) {
		const dir = "examples/basic"
		checkFixedGraph(t, dir, fixtureSetup(t, loadTestPackage(t, dir).Func("TestCounter"), ""), 8, 12, 5, 6)
	})
	t.Run("AliasMethod", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestAliasMethod"), ""), 1, 1, 1, 1)
	})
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
}

func TestFixedNamedInteger(t *testing.T) {
	const dir = "internal/compilertest/amount"
	pkg := loadTestPackage(t, dir)

	for _, name := range []string{"NonScalar", "CompareRows", "Moving", "Aborted"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
			t.Fatal(name, err)
		}
	}
}
