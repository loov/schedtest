package schedtest

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixedCase(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, dir, "TestGridShared") })
	t.Run("RowBounds", func(t *testing.T) { setTestOverlay(t, map[string]string{}); runGoTests(t, dir, "TestRowBounds") })
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct{ name, inputs string }{
		{"Pick", "inputs"}, {"Conditional", "inputs"}, {"Grid", "grids"}, {"DynamicRow", "grids"},
	} {
		name := tc.name
		t.Run(name, func(t *testing.T) {
			code, err := compileFixedSetup(pkg.Func(name))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar setupSSA = %s\nvar expectedSSA = expected%s\nvar casesSSA = %s\n", name, name, tc.inputs)
			runFixedFixture(t, dir, filepath.Join(dir, "_checks/input.go"), code, pkg.Func(name))
		})
	}
	for _, name := range []string{"UnknownPlane", "EmptyRow", "Oversize", "PointerRow"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "array.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
