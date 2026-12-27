package schedtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixedLaneObserverSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/laneobserver"
	pkg := studyPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestShared$", ".") })
	t.Run("RunTest", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestCaseObserver$", ".") })
	for _, name := range []string{"Write", "CallbackWrite", "Escape", "Dynamic", "Rebind", "Alias", "Inferred", "Outside"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}

	body, err := os.ReadFile("internal/ssac/testdata/fixed/lanes.txt")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "lanes.go")
	studyWrite(t, path, append([]byte("package "+pkg.Pkg.Name()+"\n"), body...))
	for _, name := range []string{"Direct", "Callback"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			checkFixedGraph(t, dir, fn, 13, 25, 13, 16)
			// A reader of slot zero rules out every worker swap.
			code := append(fixedWithModel(t, fn), "const statesSSA,stepsSSA,reducedSSA,edgesSSA=13,25,13,25\nconst dropLiteralSSA=false\n"...)
			runFixedStudy(t, dir, path, code, true)
		})
	}
}
