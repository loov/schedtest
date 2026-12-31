package schedtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// TestCounterName checks which instances of sync.Counter run as an atomic.
// The type arrives with Go 1.28, so the source declares a stand-in.
func TestCounterName(t *testing.T) {
	const src = `package sync
type Counter[T any] struct{ v T }
func (c *Counter[T]) Add(x T) { c.v = x }
func (c *Counter[T]) Value() T { return c.v }
type hits uint64
type alias = hits
type level uint8
func use[T any](x T) { c := new(Counter[T]); c.Add(x); c.Value() }
func uses() {
	use[int64](0); use[uint64](0); use[hits](0); use[alias](0)
	use[int8](0); use[uint8](0); use[level](0)
	use[int16](0); use[uint16](0)
	use[int32](0); use[uint32](0)
	use[float64](0); use[string]("")
}`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "counter.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Instances:  map[*ast.Ident]types.Instance{},
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	files := []*ast.File{file}
	typed, err := new(types.Config).Check("sync", fset, files, info)
	if err != nil {
		t.Fatal(err)
	}
	pkg := ssa.NewProgram(fset, ssa.InstantiateGenerics).CreatePackage(typed, files, info, false)
	pkg.Build()
	hits := typed.Scope().Lookup("hits").Type()
	calls := func(fn *ssa.Function) (list []*ssa.Function) {
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				if call, ok := ins.(*ssa.Call); ok {
					list = append(list, call.Call.StaticCallee())
				}
			}
		}
		return list
	}
	uses := calls(pkg.Func("uses"))
	if len(uses) != 13 {
		t.Fatalf("%d instances", len(uses))
	}
	for _, use := range uses {
		arg := use.TypeArgs()[0]
		add, value := "", ""
		if types.Identical(arg, types.Typ[types.Int64]) || types.Identical(arg, types.Typ[types.Uint64]) || types.Identical(arg, hits) {
			add, value = "atomic.AddCounter", "atomic.LoadCounter"
		}
		methods := calls(use)
		if got := counterName(methods[0]); got != add {
			t.Errorf("Counter[%s].Add runs as %q, want %q", arg, got, add)
		}
		if got := counterName(methods[1]); got != value {
			t.Errorf("Counter[%s].Value runs as %q, want %q", arg, got, value)
		}
	}
	// The body of the generic function has a type parameter for argument.
	for _, method := range calls(pkg.Func("use")) {
		if got := counterName(method); got != "" {
			t.Errorf("%s runs as %q", method, got)
		}
	}
}

func TestAtomicPolicies(t *testing.T) {
	for _, name := range []string{"atomic.AddBool", "atomic.OrPointer", "atomic.SwapCounter", "atomic.AndValue"} {
		if intrinsics[name] != nil {
			t.Errorf("registered unsupported %s", name)
		}
	}
	for name, op := range intrinsics {
		if op.has(writesNone) && op.has(writesFirst|writesSecond) {
			t.Errorf("%s has conflicting write policies", name)
		}
	}
}
