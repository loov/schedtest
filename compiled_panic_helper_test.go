package schedtest

import (
	"fmt"
	"testing"
)

func TestFixedPanicCases(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	t.Run("TestNativeAliasPanic", func(t *testing.T) {
		fn := fixtureSetup(t, pkg.Func("TestNativeAliasPanic"), "")
		compareFixedFixture(t, dir, "_checks/alias_panic.go", fixedWithModel(t, fn), fn)
	})
	for _, tc := range []struct{ name, cases string }{
		{"TestNativeCasePanic", "[]bool{false,true}"},
		{"TestNativeGenericIdentifier", "[]int{0,1,2,3,4,5,6}"},
		{"TestNativeNamedPanic", "[]int{0,1,2,3,4,5}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := fixtureSetup(t, pkg.Func(tc.name), "")
			code, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			pos := offsetOf(fn)
			code = fmt.Appendf(code, "\nconst sourceSSA,offsetSSA=%q,%d\nvar casesSSA=%s\n", pos.file, pos.offset, tc.cases)
			compareFixedFixture(t, dir, "_checks/panic_cases.go", code, fn)
		})
	}
}

func TestFixedPanicBoundary(t *testing.T) {
	runGoTests(t, "internal/ssac/testdata/selectcase", "TestPanicHelpers")
}
