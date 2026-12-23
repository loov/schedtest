package schedtest

import (
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

func TestContractIdentity(t *testing.T) {
	const code = `package schedtest

type ordinary struct{}
func (*ordinary) schedtest_invariant() { panic("not a check") }
func schedtest_snapshotEnd(n int) int { return n }
func schedtest_lockorderHelp(n int) { schedtest_snapshotEnd(n) }
`
	meta, err := gosource.List(".")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(meta.Dir, "model_contract_identity_test.go")
	pkg, err := loadOverlay(meta, []string{path}, map[string][]byte{path: []byte(code)})
	if err != nil {
		t.Fatal(err)
	}
	if op := intrinsicOf(pkg.Func("schedtest_snapshotEnd")); op != nil {
		t.Errorf("ordinary function treated as %v", op)
	}
	if fn := typeInvariants(pkg.Prog)[pkg.Type("ordinary").Type()]; fn != nil {
		t.Errorf("ordinary method treated as invariant %v", fn)
	}
	if _, err := readLockOrder(pkg.Prog); err != nil {
		t.Fatal(err)
	}
}
