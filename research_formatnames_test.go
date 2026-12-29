package schedtest

import "testing"

func TestFixedFormatNamesSSA(t *testing.T) {
	runTestCommand(t, boundaryDir+"/formatnames", "go", "test", "-count=1", "-run", "^Test(Case)?Names$", ".")
}
