package schedtest

import "testing"

func TestCompiledDeferredBounds(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	runStructCase(t, fixturePackage(dir), "DeferredBounds", "deferredBounds", resultField)
}
