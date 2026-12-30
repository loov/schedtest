package schedtest

import "testing"

func TestFixedStruct(t *testing.T) {
	t.Run("Counter", func(t *testing.T) {
		const dir = "examples/basic"
		checkFixedGraph(t, dir, fixtureSetup(t, loadTestPackage(t, dir).Func("TestCounter"), ""), 8, 12, 5, 6)
	})
	t.Run("AliasMethod", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestAliasMethod"), ""), 1, 1, 1, 1)
	})
	t.Run("Protected", func(t *testing.T) {
		fn := fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestProtectedMemory"), "")
		checkFixedGraph(t, modelDir, fn, 8, 12, 5, 6)
	})
}
