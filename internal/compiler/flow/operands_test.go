package flow

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"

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
		o := orderer{fn: &ssa.Function{Blocks: []*ssa.BasicBlock{start, end}}}
		o.instructions()
		if o.refs[x] != (references{first, tc.value}) || o.refs[y] != (references{other, false}) {
			t.Fatalf("%+v: got x %+v, y %+v", tc, o.refs[x], o.refs[y])
		}
	}
}

func buildSSA(t *testing.T, src string) *ssa.Package {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "example.go", "package example\n"+src, 0)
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
	typed, err := new(types.Config).Check("example", fset, files, info)
	if err != nil {
		t.Fatal(err)
	}
	pkg := ssa.NewProgram(fset, ssa.GlobalDebug).CreatePackage(typed, files, info, true)
	pkg.Build()
	return pkg
}

func TestMovedRead(t *testing.T) {
	fn := buildSSA(t, `
func change(p *int) int { *p++; return *p }
func read(p *int) int { return *p + change(p) }`).Func("read")
	block := fn.Blocks[0]
	before := slices.Clone(block.Instrs)
	order, err := OrderOperands(fn, func(types.Type) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	var emitted []ssa.Instruction
	order.EmitBlock(block, nil, func(ins ssa.Instruction) { emitted = append(emitted, ins) })
	if !slices.Equal(before, block.Instrs) {
		t.Fatal("moving a read mutated the shared SSA block")
	}
	called := false
	for _, ins := range emitted {
		switch i := ins.(type) {
		case *ssa.Call:
			called = true
		case *ssa.UnOp:
			if i.Op == token.MUL && i.X == fn.Params[0] {
				if !called {
					t.Fatal("read still precedes change")
				}
				return
			}
		}
	}
	t.Fatal("missing read")
}

func TestCheckedLookup(t *testing.T) {
	fn := buildSSA(t, `
func change(m map[int]int) int { m[0]++; return m[0] }
func read(m map[int]int) int { return m[0] + change(m) }`).Func("read")
	order, err := OrderOperands(fn, func(types.Type) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	block := fn.Blocks[0]
	typed, checks := order.TypedBlocks(fn, false)
	if len(checks) != 1 {
		t.Fatalf("got %d checks, want one", len(checks))
	}
	lookup, ok := checks[0].(*ssa.Lookup)
	if !ok || !slices.Contains(block.Instrs, checks[0]) || !slices.Contains(typed[block], checks[0]) {
		t.Fatal("typed code must prove the original lookup stable")
	}
	var checked bool
	order.EmitBlock(block, nil, func(ins ssa.Instruction) {
		if c, ok := ins.(*OperandCheck); ok {
			checked = c.Late == lookup && order.Copies[c.Early.(ssa.Instruction)] == lookup
			if slices.Contains(typed[block], c.Early.(ssa.Instruction)) || slices.Contains(typed[block], ins) {
				t.Fatal("typed code contains a synthetic instruction")
			}
		}
	})
	if !checked {
		t.Fatal("managed code did not check the same lookup")
	}
}

func TestRefusedOrder(t *testing.T) {
	fn := buildSSA(t, `
func text() string { return "a" }
func index(b bool) int { return 0 }
func read(p, q bool) byte { return text()[index(p && q)] }`).Func("read")
	order, err := OrderOperands(fn, func(types.Type) bool { return false })
	if order != nil || err == nil {
		t.Fatalf("got (%v, %v), want an error for an index across a branch", order, err)
	}
}

func TestUsesWithoutReferrers(t *testing.T) {
	// go/ssa does not track referrers of constants or globals.
	for _, x := range []ssa.Value{new(ssa.Const), new(ssa.Global)} {
		if uses := Uses(x); len(uses) != 0 {
			t.Errorf("%T has %d uses", x, len(uses))
		}
	}
}
