package schedtest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/ssac"
)

func TestFixedMutexSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/mutex"
	t.Run("SharedMemory", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestMutexShared$", ".") })
	pkg := studyPackage(t, dir)
	t.Run("Counter", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Counter"), 53, 99, 47, 168) })
	t.Run("Reset", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Reset"), 59, 139, 83, 630) })
	t.Run("Deferred", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Deferred"), 30, 44, 17, 40) })
	t.Run("Slots", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Slots"), 17, 33, 17, 30) })
	t.Run("Cycle", func(t *testing.T) {
		fn := pkg.Func("Cycle")
		if _, err := analyze(fn, ModelConfig{}); err != nil {
			t.Fatal(err)
		}
		code, err := ssac.Fixed(fn)
		if err != nil {
			t.Fatal(err)
		}
		compareFixedStudy(t, dir, "cycle", code)
	})
	for _, name := range []string{"Conditional", "Foreign", "Double", "Try", "Lookalike", "Split", "TwiceDeferred", "OtherDefer"} {
		t.Run(name, func(t *testing.T) {
			if _, err := ssac.Fixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
