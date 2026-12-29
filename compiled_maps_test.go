package schedtest

import (
	"strings"
	"testing"
)

func TestFixedMaps(t *testing.T) {
	pkg := fixturePackage(mapsDir)
	t.Run("FullTable", func(t *testing.T) {
		// Shared memory adds a separate step for each of the 1,024 stores.
		fn := pkg(t).Func("FullTable")
		checkCompiledGraph(t, mapsDir, fn, fixedWithCrosscheck(t, fn, 4096, -1), 1, 1, 1, 1, 0)
	})
	for _, name := range []string{"MissingRead", "MissingWrite"} {
		t.Run(name, func(t *testing.T) { checkFaultArms(t, mapsDir, pkg(t).Func(name), 1, noLock) })
	}
	for _, name := range []string{"Rebound", "Unsupported", "NilWrite", "CheckWrite", "TooLarge", "Growing", "UnknownSize", "MapEscape", "ChangedOperand", "PausedOperand"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "maps.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedSharedMaps(t *testing.T) {
	pkg := fixturePackage(mapsDir)
	for _, name := range []string{"Borrow", "LocalRange"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg(t).Func(name)
			a, err := analyze(fn, ModelConfig{SharedMemory: true})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := emitFixed(fn, &a); err == nil || !strings.Contains(err.Error(), "maps.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
