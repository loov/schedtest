package schedtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixedFormatSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/fixed"
	pkg := studyPackage(t, dir)
	for _, name := range []string{"Width", "Precision", "Index", "AliasFormat", "AliasOperand", "Formatter", "FormatterPointer", "LocalFormat", "LoopFormat", "RepeatedQuote", "GenericFormat", "GenericOperand", "SideEffectFormat"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "format.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("Pause", func(t *testing.T) { compareFixedStudy(t, dir, "format", fixedWithModel(t, pkg.Func("FormatPause"))) })
	const model = "internal/modeltest"
	cases := studyPackage(t, model).Func("TestGoBehavior").AnonFuncs
	t.Run("Errno", func(t *testing.T) { checkFixedGraph(t, model, cases[63], 1, 1, 1, 1) })
	// Go keeps the name of a concrete format operand for both a
	// mismatched verb and an extra argument. The interpreter reports
	// a limitation rather than exposing the underlying type.
	body, err := os.ReadFile(dir + "/namedformat.txt")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "format.go")
	studyWrite(t, path, body)
	for i, name := range []string{"WrongVerb", "Extra"} {
		t.Run(name, func(t *testing.T) { runFixedStudy(t, model, path, fixedWithModel(t, cases[57+i]), true) })
	}
}
