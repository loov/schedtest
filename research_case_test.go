package schedtest

import (
	"fmt"
	"testing"
)

func TestFixedCaseSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	pkg := studyPackage(t, dir)
	for _, name := range []string{"Pick", "Conditional"} {
		t.Run(name, func(t *testing.T) {
			code, err := boundaryCode(pkg.Func(name))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nvar setupSSA = %s\nvar expectedSSA = expected%s\n", name, name)
			runFixedStudy(t, dir, dir+"/check.txt", code, true)
		})
	}
}
