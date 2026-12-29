package schedtest

import (
	"strings"
	"testing"
)

func TestFixedFormat(t *testing.T) {
	const dir = "internal/ssac/testdata/fixed"
	pkg := loadTestPackage(t, dir)
	for _, name := range []string{"Width", "Precision", "Index", "AliasFormat", "AliasOperand", "Formatter", "FormatterPointer", "LocalFormat", "LoopFormat", "RepeatedQuote", "GenericFormat", "GenericOperand", "SideEffectFormat"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "format.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("Pause", func(t *testing.T) {
		compareFixedFixture(t, dir, "format", fixedWithModel(t, pkg.Func("FormatPause")), pkg.Func("FormatPause"))
	})
	const model = "internal/modeltest"
	cases := loadTestPackage(t, model).Func("TestGoBehavior").AnonFuncs
	t.Run("Errno", func(t *testing.T) { checkFixedGraph(t, model, cases[63], 1, 1, 1, 1) })
	for i, name := range []string{"WrongVerb", "Extra"} {
		t.Run(name, func(t *testing.T) { checkFixedGraph(t, model, cases[57+i], 1, 1, 1, 1) })
	}
}
