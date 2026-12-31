package schedtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/compiler/typeinfo"
	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/modeltest/testdata/contract"
	"golang.org/x/tools/go/ssa"
)

func TestLocalTypeNumbers(t *testing.T) {
	fset := token.NewFileSet()
	var files []*ast.File
	for _, src := range []string{
		`package p
 type Top int
 func first() { type _ int; type alias = Top }`,
		`package p
 func second() { for { type item int; break } }`,
	} {
		file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}}
	pkg, err := new(types.Config).Check("example/p", fset, files, info)
	if err != nil {
		t.Fatal(err)
	}
	prog := ssa.NewProgram(fset, 0)
	src := prog.CreatePackage(pkg, files, info, true)
	typeinfo.NumberLocals(src, files)
	p := modelExecution{compiledProgram: &compiledProgram{analysis: analysis{functions: []*ssa.Function{src.Func("second")}}}}
	for id, obj := range info.Defs {
		if id.Name == "item" {
			if got := p.writeType(obj.Type(), true); got != "example/p.item·2" {
				t.Fatalf("got %q", got)
			}
			if got := p.runtimeTypeName(obj.Type()); got != "p.item" {
				t.Fatalf("got %q", got)
			}
			return
		}
	}
	t.Fatal("missing local type")
}

// TestTypeCheckCount counts the checks of an embedded value with an
// invariant. A second check through the enclosing struct would pass
// and fail with the first.
func TestTypeCheckCount(t *testing.T) {
	for _, tt := range []struct {
		setup func(*Scenario)
		want  int
	}{
		{func(s *Scenario) {
			v := &contract.Panel{Gauge: &contract.Gauge{}}
			s.Go("a", func(*Actor) { v.N++ })
		}, 1},
		{func(s *Scenario) {
			v := &contract.Panel{}
			s.Go("a", func(*Actor) { v.N++ })
		}, 0},
		{func(s *Scenario) {
			v := &contract.Dial{}
			s.Go("a", func(*Actor) { v.N++ })
		}, 1},
		{func(s *Scenario) {
			v := &[2]contract.Dial{}
			s.Go("a", func(*Actor) { v[1].N++ })
		}, 2},
	} {
		m, err := Compile(tt.setup)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(managed(m).typeChecks); got != tt.want {
			t.Errorf("%d checks, want %d", got, tt.want)
		}
	}
}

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
	path := filepath.Join(meta.Dir, "model_types_test.go")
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
