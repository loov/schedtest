package schedtest

import (
	"bytes"
	"strings"
	"testing"
)

func TestFixedSetupHelperSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/setuphelper"
	pkg := studyPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestShared$", ".") })
	for _, name := range []string{"Distinct", "Shared"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			before, err := studyFixed(fn)
			if err != nil {
				t.Fatal(err)
			}
			checkFixedGraph(t, dir, fn, 8, 12, 5, 6)
			after, err := studyFixed(fn)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("unstable setup emission: %v", err)
			}
		})
	}
	for _, name := range []string{"Mutable", "CapturedStore", "Recursive", "Branch", "Nil"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedSetupHelperModelSSA(t *testing.T) {
	const dir = "internal/modeltest"
	setups := studyPackage(t, dir).Func("TestWriterMutexWindows").AnonFuncs
	t.Run("Lock", func(t *testing.T) { checkFixedGraph(t, dir, setups[0], 49, 77, 29, 149) })
	t.Run("TryLock", func(t *testing.T) { checkFixedGraph(t, dir, setups[1], 56, 88, 34, 152) })
}
