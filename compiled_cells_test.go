package schedtest

import (
	"strings"
	"testing"
)

func TestFixedCellResults(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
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
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			if tc.name == "FreshCells" || tc.name == "PublishCell" {
				code := frameCode(t, fn, pkg.Func("freshCell"))
				checkCompiledGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			}
		})
	}
	if _, err := compileFixedSetup(pkg.Func("RepeatedCell")); err == nil || !strings.Contains(err.Error(), "cells_test.go:") || !strings.Contains(err.Error(), "unsupported operation in loop") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
}
