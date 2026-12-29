package schedtest

import (
	"strings"
	"testing"
)

func TestFixedCallbackSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Callback", 6, 7, 2, 2},
		{"GuardedCallback", 3, 4, 2, 2},
		{"SelectedCallback", 4, 5, 2, 2},
		{"WrappedCallback", 8, 9, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all) })
	}
	for _, name := range []string{"ReplaceCallback", "EscapeCallback", "NilCallback"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "callback.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("Unused", func(t *testing.T) {
		const model = "internal/modeltest"
		fn := loadTestPackage(t, model).Func("TestUnusedCallback").AnonFuncs[0]
		checkFixedGraph(t, model, fn, 1, 1, 1, 1)
	})
}
