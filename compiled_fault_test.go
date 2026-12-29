package schedtest

import (
	"fmt"
	"os"
	"path/filepath"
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
	code = fmt.Appendf(code, "const badSSA = %d\nfunc heldSSA(s worldSSA) bool { return %s }\n", bad, locked)
	body, err := os.ReadFile("internal/ssac/testdata/fixed/faultarms.txt")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "faultarms.go")
	writeTestFile(t, path, append([]byte("package "+fn.Pkg.Pkg.Name()+"\n"), body...))
	runFixedFixture(t, dir, path, code, true)
}
