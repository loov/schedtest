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
		compareFixedFixture(t, dir, "_checks/format.go", fixedWithModel(t, pkg.Func("FormatPause")), pkg.Func("FormatPause"))
	})
	const model = "internal/modeltest"
	modelPkg := fixturePackage(model)
	for name, row := range map[string]string{"Errno": "fmt formats an errno with its verb", "WrongVerb": "fmt names a named type in a verb error", "Extra": "fmt names a named type without a verb"} {
		t.Run(name, func(t *testing.T) {
			checkFixedGraph(t, model, fixtureSetup(t, modelPkg(t).Func("TestGoBehavior"), row), 1, 1, 1, 1)
		})
	}
}
