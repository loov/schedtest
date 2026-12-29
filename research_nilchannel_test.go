package schedtest

import (
	"strings"
	"testing"
)

func TestFixedNilChannelSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := loadTestPackage(t, dir)
	t.Run("Limits", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg.Func("DisabledPointer")); err == nil || !strings.Contains(err.Error(), "nil.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("Boundary", func(t *testing.T) {
		runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestDisabled(Shared)?$", ".")
	})
	t.Run("Disabled", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("Disabled"), 4, 5, 2, 2)
	})
	const model = "internal/modeltest"
	m := loadTestPackage(t, model)
	t.Run("TestChannels", func(t *testing.T) {
		checkFixedGraph(t, model, m.Func("TestChannels").AnonFuncs[0], 14, 20, 7, 12)
	})
	t.Run("TestBufferedHandoff", func(t *testing.T) {
		checkFixedGraph(t, model, m.Func("TestBufferedHandoff").AnonFuncs[1], 19, 30, 12, 25)
	})
}
