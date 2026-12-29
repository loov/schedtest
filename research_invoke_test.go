package schedtest

import (
	"strings"
	"testing"
)

func TestFixedInterfaceCall(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"InterfaceCall", 10, 13, 4, 4},
		{"DirectInterface", 4, 5, 2, 2},
		{"BranchReceiver", 9, 11, 3, 3},
		{"BranchCopies", 12, 15, 4, 4},
		{"ThreeReceivers", 8, 10, 3, 3},
		{"FiveReceivers", 17, 26, 10, 10},
		{"ThreeCallbacks", 8, 10, 3, 3},
		{"ForwardReceiver", 12, 15, 4, 4},
		{"DirectForward", 6, 7, 2, 2},
		{"ClosureForward", 4, 5, 2, 2},
		{"HelperReceiver", 10, 11, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all) })
	}
	for _, name := range []string{
		"NilInterface", "PointerInterface", "ReadInterface", "PartialSwitch", "PointerSwitch",
		"CapturedReceiver", "LoopReceiver", "ReadForward", "PointerForward", "LoopForward",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "interface.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
