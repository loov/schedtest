package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestFixedMaps(t *testing.T) {
	const dir = "internal/ssac/testdata/maps"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"FullTable", 1, 1, 1, 1},
		{"FinalWrite", 1, 1, 1, 1},
		{"Nested", 8, 12, 5, 6},
		{"Repeated", 1, 1, 1, 1},
		{"Totals", 7, 7, 1, 1},
		{"Forward", 3, 3, 1, 1},
		{"Parameter", 1, 1, 1, 1},
		{"Borrow", 5, 5, 2, 2},
		{"Missing", 1, 1, 1, 1},
		{"LocalRange", 8, 12, 5, 6},
		{"LocalDead", 3, 4, 2, 2},
		{"Range", 5, 5, 3, 3},
		{"Erase", 3, 5, 3, 3},
		{"Alias", 6, 7, 2, 2},
		{"Merge", 8, 12, 6, 6},
		{"Group", 26, 54, 29, 90},
	} {
		t.Run(tc.name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all) })
	}
	for _, name := range []string{"MissingRead", "MissingWrite"} {
		t.Run(name, func(t *testing.T) { checkFaultArms(t, dir, pkg.Func(name), 1, "false") })
	}
	for _, name := range []string{"Rebound", "Unsupported", "NilWrite", "CheckWrite", "TooLarge", "Growing", "UnknownSize", "MapEscape", "ChangedOperand", "PausedOperand"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "maps.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedExercise(t *testing.T) {
	const dir = "internal/ssac/testdata/dynamic"
	pkg := loadTestPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("exercise"), 7, 7, 2, 2)
	setTestOverlay(t, map[string]string{})
	runGoTests(t, dir, "TestCompiledExercise")
}

func TestFixedSharedMaps(t *testing.T) {
	const dir = "internal/ssac/testdata/maps"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Alias", 21, 22, 2, 2},
		{"Merge", 30, 57, 29, 90},
		{"Range", 13, 13, 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			a, err := analyze(fn, ModelConfig{SharedMemory: true})
			if err != nil {
				t.Fatal(err)
			}
			code, err := emitFixed(fn, &a)
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nfunc modelSSA(cfg st.ModelConfig)(st.Machine[st.ModelState],error){cfg.SharedMemory=true;return cfg.Compile(%s)}\n", fn.Name())
			checkCompiledGraph(t, dir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
		})
	}
	for _, name := range []string{"Borrow", "LocalRange"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			a, err := analyze(fn, ModelConfig{SharedMemory: true})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := emitFixed(fn, &a); err == nil || !strings.Contains(err.Error(), "maps.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	setTestOverlay(t, map[string]string{})
	runGoTests(t, dir, "TestSharedMaps")
}
