package schedtest

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// Machines can share the registers live at a call, but the operation
// and the first snapshot at that call belong to the machine.
func TestSharedFunctionLayout(t *testing.T) {
	meta, err := gosource.List("internal/modeltest")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(meta.Dir, "layout.go")
	load := func(expr string) *ssa.Package {
		src := "package modeltest\nvar global = 1\nfunc pause() {}\nfunc run(p *int) int { pause(); return " + expr + " }"
		pkg, err := loadOverlay(meta, []string{file}, map[string][]byte{file: []byte(src)})
		if err != nil {
			t.Fatal(err)
		}
		programScopes.Store(pkg.Prog, newScopes(pkg.Prog))
		t.Cleanup(func() { programScopes.Delete(pkg.Prog) })
		return pkg
	}
	pkg := load("*p")
	fn, pause := pkg.Func("run"), pkg.Func("pause")
	var runs [8]*function
	var wg sync.WaitGroup
	for i := range runs {
		wg.Go(func() {
			p := &program{funcs: map[*ssa.Function]*function{}}
			if i%2 == 0 {
				p.yields = map[*ssa.Function]bool{pause: true}
			}
			f := p.compiledFunction(fn)
			f.keep[0] = &registerLayout{baseID: int64(i)}
			runs[i] = f
		})
	}
	wg.Wait()
	first := runs[0]
	for i, f := range runs {
		if &first.code[0] != &f.code[0] || &first.live[0] != &f.live[0] {
			t.Fatal("duplicate layout")
		}
		if (f.ops[0].op == intrinsics["runtime.Gosched"]) != (i%2 == 0) || f.keep[0].baseID != int64(i) {
			t.Errorf("machine %d got another machine's binding or snapshot", i)
		}
	}
	ref := (&program{reference: true}).layout(fn)
	if &ref.code[0] == &first.code[0] {
		t.Fatal("reference reused the optimized layout")
	}
	edited := (&program{}).layout(load("0").Func("run"))
	if len(edited.code) >= len(first.code) {
		t.Fatal("overlay retained the original load")
	}

	// A folded global initializer omits the store only in that machine.
	init := pkg.Func("init")
	p := &program{analysis: analysis{pkgInit: init}}
	full := p.layout(init)
	for _, ins := range full.code {
		if store, ok := ins.(*ssa.Store); ok && store.Addr == pkg.Var("global") {
			p.preinitialized = map[ssa.Instruction]bool{ins: true}
		}
	}
	if len(p.layout(init).code) != len(full.code)-1 {
		t.Fatal("reused the unfiltered initializer")
	}
}
