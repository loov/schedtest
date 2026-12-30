package compiler

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// Check the layout decision before lowering. This also covers valid Go
// aliases that the rest of the fixed compiler cannot yet represent.
func TestArrayStride(t *testing.T) {
	for _, tc := range []struct {
		name, setup, actor, check string
		want                      int
	}{
		{"common", "", "a[0]++; a[64]++", "a[32]", 5},
		{"odd", "", "a[64]++", "a[1]", 0},
		{"initialized", "a[1] = 2", "a[64]++", "a[0]", 0},
		{"alias", "p := &a; p[1]++", "a[64]++", "a[0]", 0},
		{"slice", "", "a[64]++; s := a[:]; s[1]++", "a[0]", 0},
		{"copy", "", "a[64]++; b := a; _ = b[1]", "a[0]", 0},
		{"address", "", "inc(&a[64])", "a[0]", 0},
		{"nested", "", "func(){a[1]++}(); a[64]++", "a[0]", 0},
		{"loop", "", "for i:=0;i<65;i++ {a[i]++}", "a[64]", 0},
		{"unknown", "", "a[i*32]++", "a[64]", 0},
		{"generic", "", "update(&a)", "a[64]", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			src := `package p
				func inc(v *int) { *v++ }
				func update[T ~int](p *[65]T) { p[1]++ }
				func setup() (func(int), func() int) {
					var a [65]int
					` + tc.setup + `
					return func(i int){ ` + tc.actor + ` }, func() int { return ` + tc.check + ` }
				}`
			file, err := parser.ParseFile(fset, "p.go", src, 0)
			if err != nil {
				t.Fatal(err)
			}
			files := []*ast.File{file}
			info := &types.Info{
				Types:     make(map[ast.Expr]types.TypeAndValue),
				Defs:      make(map[*ast.Ident]types.Object),
				Uses:      make(map[*ast.Ident]types.Object),
				Instances: make(map[*ast.Ident]types.Instance),
				Scopes:    make(map[ast.Node]*types.Scope),
			}
			p, err := new(types.Config).Check("p", fset, files, info)
			if err != nil {
				t.Fatal(err)
			}
			prog := ssa.NewProgram(fset, ssa.GlobalDebug|ssa.InstantiateGenerics)
			pkg := prog.CreatePackage(p, files, info, true)
			pkg.Build()
			fn := pkg.Func("setup")
			alloc := fn.Blocks[0].Instrs[0].(*ssa.Alloc)
			actor, check := fn.AnonFuncs[0].FreeVars[0], fn.AnonFuncs[1].FreeVars[0]
			e := emitter{
				fields: map[ssa.Value]int{alloc: 0},
				types:  []types.Type{indexedArray(alloc.Type())},
				groups: []*body{{layout: &layout{}, captures: map[ssa.Value]int{actor: 0}}},
				checks: []*body{{layout: &layout{}, captures: map[ssa.Value]int{check: 0}}},
			}
			e.planStrides()
			if got := e.arrayShift[0]; got != tc.want {
				t.Fatalf("shift %d, want %d", got, tc.want)
			}
			e.arrayShift = nil
			e.sharedMemory = true
			e.planStrides()
			if e.arrayShift[0] != 0 {
				t.Fatal("packed a shared memory location")
			}
		})
	}
}
