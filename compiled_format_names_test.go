package schedtest

import "testing"

func TestFixedFormatNames(t *testing.T) {
	runTestCommand(t, boundaryDir+"/formatnames", "go", "test", "-count=1", "-run", "^Test(Case)?Names$", ".")
}
