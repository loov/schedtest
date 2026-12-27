package schedtest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/ssac"
)

func TestFixedDeliverySSA(t *testing.T) {
	const dir = "examples/channel"
	fn := studyPackage(t, dir).Func("TestDelivery").AnonFuncs[0]
	if _, err := analyze(fn, ModelConfig{}); err != nil {
		t.Fatal(err)
	}
	code, err := ssac.Fixed(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkFixedStudy(t, dir, "delivery", code)
}

func TestFixedAssertionSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/fixed"
	pkg := studyPackage(t, dir)
	for _, name := range []string{"SharedArgs", "LateStore", "AliasArgs", "PointerArg", "HelperArg", "DynamicWidth", "Repeated"} {
		t.Run(name, func(t *testing.T) {
			if _, err := ssac.Fixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "assert.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	fn := pkg.Func("Assert")
	if _, err := analyze(fn, ModelConfig{}); err != nil {
		t.Fatal(err)
	}
	code, err := ssac.Fixed(fn)
	if err != nil {
		t.Fatal(err)
	}
	compareFixedStudy(t, dir, "assert", code)
}
