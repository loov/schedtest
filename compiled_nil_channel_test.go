package schedtest

import (
	"strings"
	"testing"
)

func TestFixedNilChannel(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := loadTestPackage(t, dir)
	t.Run("Limits", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg.Func("DisabledPointer")); err == nil || !strings.Contains(err.Error(), "nil.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("Boundary", func(t *testing.T) {
		runGoTests(t, dir, "TestDisabledShared", "TestDisabled")
	})
	t.Run("Disabled", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("Disabled"), 4, 5, 2, 2)
	})
	const model = "internal/modeltest"
	m := loadTestPackage(t, model)
	t.Run("TestChannels", func(t *testing.T) {
		checkFixedGraph(t, model, fixtureSetup(t, m.Func("TestChannels"), ""), 14, 20, 7, 12)
	})
	t.Run("TestBufferedHandoff", func(t *testing.T) {
		checkFixedGraph(t, model, fixtureSetup(t, m.Func("TestBufferedHandoff"), "full"), 19, 30, 12, 25)
	})
}
