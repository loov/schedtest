package schedtest

import (
	"fmt"
	"testing"
)

func TestFixedPanicCases(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	t.Run("TestNativeAliasPanic", func(t *testing.T) {
		fn := pkg.Func("TestNativeAliasPanic").AnonFuncs[0]
		compareFixedFixture(t, dir, "aliaspanic", fixedWithModel(t, fn), fn)
	})
	for _, tc := range []struct{ name, cases string }{
		{"TestNativeCasePanic", "[]bool{false,true}"},
		{"TestNativeGenericIdentifier", "[]int{0,1,2,3,4,5,6}"},
		{"TestNativeNamedPanic", "[]int{0,1,2,3,4,5}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name).AnonFuncs[0]
			code, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			pos := fn.Prog.Fset.Position(fn.Pos())
			code = fmt.Appendf(code, "\nconst sourceSSA,lineSSA=%q,%d\nvar casesSSA=%s\n", pos.Filename, pos.Line, tc.cases)
			compareFixedFixture(t, dir, "paniccases", code, fn)
		})
	}
}

func TestFixedPanicBoundary(t *testing.T) {
	runTestCommand(t, "internal/ssac/testdata/selectcase", "go", "test", "-count=1", "-run", "^TestPanicHelpers$", ".")
}
