package schedtest

import "testing"

func TestFixedCaseSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/caseinput"
	fn := studyPackage(t, dir).Func("Pick")
	code, err := boundaryCode(fn)
	if err != nil {
		t.Fatal(err)
	}
	runFixedStudy(t, dir, dir+"/check.txt", code, true)
}
