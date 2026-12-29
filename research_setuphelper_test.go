package schedtest

import (
	"bytes"
	"strings"
	"testing"
)

func TestFixedSetupHelperSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/setuphelper"
	pkg := loadTestPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) { runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestShared$", ".") })
	for _, name := range []string{"Distinct", "Shared", "Constructors", "ReturnedArgument"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			before, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			checkFixedGraph(t, dir, fn, 8, 12, 5, 6)
			after, err := compileFixedSetup(fn)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("unstable setup emission: %v", err)
			}
		})
	}
	t.Run("Branch", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Branch"), 1, 1, 1, 1) })
	t.Run("Receivers", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Receivers"), 15, 24, 10, 20) })
	t.Run("Modes", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Modes"), 21, 32, 13, 31) })
	for _, name := range []string{
		"Mutable", "CapturedStore", "Recursive", "Nil",
		"ReboundResult", "ReboundResultInActor", "NilResult",
		"Lookalike", "Closure", "Rebound", "ReboundInActor", "NilReceiver", "WrongReceiver",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedSetupHelperModelSSA(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	setups := pkg.Func("TestWriterMutexWindows").AnonFuncs
	t.Run("Lock", func(t *testing.T) { checkFixedGraph(t, dir, setups[0], 49, 77, 29, 149) })
	t.Run("TryLock", func(t *testing.T) { checkFixedGraph(t, dir, setups[1], 56, 88, 34, 152) })
	for _, name := range []string{"fusedUnlock", "fusedDeferredUnlock", "fusedWriteUnlock"} {
		t.Run(name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(name), 20, 29, 11, 23) })
	}
	t.Run("fusedReadUnlock", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("fusedReadUnlock"), 24, 35, 13, 31) })
}
