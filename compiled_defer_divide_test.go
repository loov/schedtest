package schedtest

import "testing"

func TestCompiledDeferredDivide(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	runStructCase(t, fixturePackage(dir), "DeferredDivide", "divideResult", "")
}
