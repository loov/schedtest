package schedtest

import (
	"fmt"
	"testing"
)

func TestFixedPanicCasesSSA(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := studyPackage(t, dir)
	for _, tc := range []struct{ name, cases string }{
		{"TestNativeCasePanic", "[]bool{false,true}"},
		{"TestNativeGenericIdentifier", "[]int{0,1,2,3,4,5,6}"},
		{"TestNativeNamedPanic", "[]int{0,1,2,3,4,5}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name).AnonFuncs[0]
			code, err := studyFixed(fn)
			if err != nil {
				t.Fatal(err)
			}
			pos := fn.Prog.Fset.Position(fn.Pos())
			code = fmt.Appendf(code, "\nconst sourceSSA,lineSSA=%q,%d\nvar casesSSA=%s\n", pos.Filename, pos.Line, tc.cases)
			compareFixedStudy(t, dir, "paniccases", code)
		})
	}
}

func TestFixedPanicBoundarySSA(t *testing.T) {
	studyRun(t, "internal/ssac/testdata/selectcase", "go", "test", "-count=1", "-run", "^TestPanicHelpers$", ".")
}
