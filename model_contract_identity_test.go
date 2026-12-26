package schedtest

import (
	"go/types"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

func TestContractIdentity(t *testing.T) {
	const code = `package schedtest

//schedtest:invariant true
type checked struct{}
type post struct{}
//schedtest:ensures true
func (p *post) check() {}
type embedded struct{ *post; checked }
type generic[T comparable] struct{ value T }
//schedtest:ensures g.value == result
func (g generic[T]) check() (result T) { return g.value }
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
	for name, want := range map[string]int{"post": 1, "checked": 0, "embedded": 1, "generic": 1} {
		typ := pkg.Type(name).Type()
		if methods := types.NewMethodSet(types.NewPointer(typ)); methods.Len() != want {
			t.Errorf("%s gained methods: %v", name, methods)
		}
	}
	if fn := typeInvariants(pkg.Prog)[pkg.Type("checked").Type()]; fn == nil {
		t.Error("lost invariant")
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
