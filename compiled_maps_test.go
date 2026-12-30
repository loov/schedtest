package schedtest

import (
	"testing"
)

func TestFixedMaps(t *testing.T) {
	pkg := fixturePackage(mapsDir)
	t.Run("FullTable", func(t *testing.T) {
		// Shared memory adds a separate step for each of the 1,024 stores.
		fn := pkg(t).Func("FullTable")
		checkCompiledGraph(t, mapsDir, fn, fixedWithBudget(t, fn, 4096), 1, 1, 1, 1, 0)
	})
}
