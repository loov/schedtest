package schedtest

import "testing"

func TestCompiledSilentRoot(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("SilentRoot")
	code := frameCode(t, fn, pkg.Func("silentRoot"))
	checkFixedFixture(t, dir, "_checks/silent_root.go", code)
	checkCompiledGraph(t, dir, fn, code, 6, 7, 3, 3, 0)
	checkFixedGraph(t, dir, fn, 6, 7, 3, 3)
}
