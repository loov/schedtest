package schedtest

import (
	"fmt"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// Each actor has a single binary choice. Check the original runtime
// fault on one arm and ordinary completion on the other, including
// ownership after the deferred unlock on both paths.
func checkFaultArms(t *testing.T, dir string, fn *ssa.Function, bad int, locked string) {
	t.Helper()
	checkFaultCode(t, dir, fn, fixedWithModel(t, fn), bad, locked)
}

func checkFaultCode(t *testing.T, dir string, fn *ssa.Function, code []byte, bad int, locked string) {
	t.Helper()
	params := fmt.Sprintf("Bad:%d,Held:func(s worldSSA)bool{return %s}", bad, locked)
	runMachineChecks(t, dir, fn, code, "Fault", "machineSSA", params, true)
}
