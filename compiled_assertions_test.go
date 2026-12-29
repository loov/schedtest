package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestFixedDelivery(t *testing.T) {
	const dir = "examples/channel"
	fn := fixtureSetup(t, loadTestPackage(t, dir).Func("TestDelivery"), "")
	checkFixedGraph(t, dir, fn, 9, 12, 4, 6)
}

func TestFixedAssertion(t *testing.T) {
	const dir = "internal/ssac/testdata/fixed"
	pkg := loadTestPackage(t, dir)
	for _, name := range []string{"SharedArgs", "LateStore", "AliasArgs", "PointerArg", "HelperAliasArgs", "HelperPointerArg", "DynamicWidth", "Repeated", "NamedError"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "assert.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	fn := pkg.Func("Assert")
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	compareFixedFixture(t, dir, "_checks/assert.go", code, fn)
}

func TestFixedHelperAssertions(t *testing.T) {
	const dir = "internal/ssac/testdata/fixed"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct{ name, message string }{
		{"HelperArg", "inside helper"},
		{"NamedAssertion", "int8 -1 -1 true"},
		{"DurationAssertion", "int64 3 3"},
		{"HelperValues", "n=3 prior=7 ready=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixedWithModel(t, pkg.Func(tc.name))
			code = fmt.Appendf(code, "const messageSSA = %q\n", tc.message)
			compareFixedFixture(t, dir, "_checks/assert_helper.go", code, pkg.Func(tc.name))
		})
	}
}
