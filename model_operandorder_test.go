package schedtest

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

func TestOperandReferences(t *testing.T) {
	for _, tc := range []struct {
		firstAddr, lastAddr, value bool
	}{
		{true, true, false},
		{true, false, true},
		{false, true, true},
		{false, false, true},
	} {
		x, y := new(ssa.Parameter), new(ssa.Parameter)
		first := &ssa.DebugRef{X: x, IsAddr: tc.firstAddr}
		other := &ssa.DebugRef{X: y, IsAddr: true}
		last := &ssa.DebugRef{X: x, IsAddr: tc.lastAddr}
		end := &ssa.BasicBlock{Index: 1, Instrs: []ssa.Instruction{last}}
		start := &ssa.BasicBlock{Instrs: []ssa.Instruction{first, other}, Succs: []*ssa.BasicBlock{end}}
		o := operandOrderer{fn: &ssa.Function{Blocks: []*ssa.BasicBlock{start, end}}}
		o.instructions()
		if o.refs[x] != (operandRefs{first, tc.value}) || o.refs[y] != (operandRefs{other, false}) {
			t.Fatalf("%+v: got x %+v, y %+v", tc, o.refs[x], o.refs[y])
		}
	}
}

// A shared order must refer to the current program's instructions even
// when an overlay changes the operand order at the same source position.
func TestSharedOperandOrder(t *testing.T) {
	meta, err := gosource.List("internal/modeltest")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(meta.Dir, "order.go")
	load := func(expr string) *ssa.Function {
		source := "package modeltest\nfunc change(p *int) int { *p++; return *p }\nfunc read(p *int) int { return " + expr + " }"
		pkg, err := loadOverlay(meta, []string{file}, map[string][]byte{file: []byte(source)})
		if err != nil {
			t.Fatal(err)
		}
		programScopes.Store(pkg.Prog, newScopes(pkg.Prog))
		t.Cleanup(func() { programScopes.Delete(pkg.Prog) })
		return pkg.Func("read")
	}
	fn := load("*p + change(p)")
	edited := load("change(p) + *p")
	var orders [8]*operandOrder
	var wg sync.WaitGroup
	for i := range orders {
		wg.Go(func() {
			orders[i] = orderOperands(fn)
			if orderOperands(edited) != nil {
				t.Error("moved an operand in the edited program")
			}
		})
	}
	wg.Wait()
	for _, order := range orders {
		if order == nil || order != orderOperands(fn) {
			t.Fatal("missing or unshared operand order")
		}
	}
}
