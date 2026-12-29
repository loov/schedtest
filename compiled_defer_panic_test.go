package schedtest

import "testing"

func TestCompiledDeferPanic(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	runStructCase(t, fixturePackage(dir), "DeferPanic", "deferredExit", resultField)
}
