package schedtest

import "testing"

func TestCompiledDeferredReceive(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := fixturePackage(dir)
	t.Run("DeferredReceive", func(t *testing.T) {
		p := pkg(t)
		fn := p.Func("DeferredReceive")
		for _, code := range [][]byte{fixedWithModel(t, fn), frameCode(t, fn, p.Func("receiveResult"))} {
			checkCompiledGraph(t, dir, fn, code, 15, 23, 9, 18, 0)
		}
	})
	t.Run("DeferredReceivePanic", func(t *testing.T) { runStructCase(t, pkg, "DeferredReceivePanic", "receiveResult", "") })
}
