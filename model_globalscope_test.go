package schedtest

import (
	"go/token"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/compiler/flow"
	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// The lists can overlap. A test may call a helper that initialization
// also reaches indirectly. Keep the order and multiplicity of each scan.
func TestGlobalUsers(t *testing.T) {
	g, h := new(ssa.Global), new(ssa.Global)
	body := func(code ...ssa.Instruction) *ssa.Function {
		return &ssa.Function{Blocks: []*ssa.BasicBlock{{Instrs: code}}}
	}
	read := &ssa.UnOp{Op: token.MUL, X: g}
	write := &ssa.Store{Addr: g, Val: h}
	reader, writer := body(read), body(read, write)
	other := body(&ssa.UnOp{Op: token.MUL, X: h})
	call := body(&ssa.Call{Call: ssa.CallCommon{Value: writer}})
	s := initScope{
		init:     []*ssa.Function{other, writer},
		indirect: []*ssa.Function{reader, writer},
		tests:    []*ssa.Function{other, writer, reader},
		other:    []*ssa.Function{other, reader, call},
	}
	s.indexUses()
	if !slices.Equal(s.initUsers[g], []*ssa.Function{writer}) ||
		!slices.Equal(s.preRunUsers[g], []*ssa.Function{reader, writer, writer, reader}) ||
		!slices.Equal(s.otherUsers[g], []*ssa.Function{reader}) ||
		!slices.Equal(s.initUsers[h], []*ssa.Function{other, writer}) ||
		!slices.Equal(s.uses[g][writer], []ssa.Instruction{read, write}) {
		t.Fatal("global uses changed order or repeated instructions")
	}
	var a analysis
	if a.changedBy(initializer{global: g}, &s) != writer {
		t.Error("missed write before setup")
	}
	if !a.writtenOutsideInit(&s, g, ModelConfig{}) {
		t.Error("missed a caller that never names the global")
	}
	s.other = s.other[:2]
	if a.writtenOutsideInit(&s, g, ModelConfig{}) {
		t.Error("read counted as a write")
	}
}

func TestGlobalWriterOrder(t *testing.T) {
	meta, err := gosource.List("internal/modeltest")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(meta.Dir, "writers_test.go")
	const src = `package modeltest
var g int
func TestFirst(){ first() }
func TestSecond(){ second() }
func first(){g++}
func second(){g++}
`
	pkg, err := loadOverlay(meta, []string{file}, map[string][]byte{file: []byte(src)})
	if err != nil {
		t.Fatal(err)
	}
	for _, tests := range [][]*ssa.Function{{pkg.Func("TestFirst"), pkg.Func("TestSecond")}, {pkg.Func("TestSecond"), pkg.Func("TestFirst")}} {
		s := &initScope{other: tests}
		s.tests = s.testCode()
		s.indexUses()
		var a analysis
		if got := a.changedBy(initializer{global: pkg.Var("g")}, s); got != pkg.Func("first") {
			t.Errorf("writer %v", got)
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
	var orders [8]*flow.Order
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

func TestScenarioHelperScope(t *testing.T) {
	meta, err := gosource.List("internal/modeltest")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(meta.Dir, "helpers_test.go")
	const source = `package modeltest
import st "github.com/loov/schedtest"
var g, h, k, l, m, n int
var inactive, closure, active, activeArray, unknown int
func unused(*S) { inactive++ }
func used(*S) { active++ }
func maybe(*S) { unknown++ }
func table(i int) {
	fs := []func(*S){unused, used}
	pass(fs[1])
	type setup func(*S)
	a := [...]setup{func(*S){ closure += i }, func(*S){ activeArray += i }}
	pass(a[1])
	other := []func(*S){maybe, used}
	pass(other[i])
}
type S = st.Scenario
func init() { initialize(nil) }
func initialize(*S) { g++ }
func direct(*S) { h++ }
func pass(f func(*S)) { f(nil) }
func indirect(*S) { k++ }
func generic[T any](*S, T) { l++ }
type worker int
func (worker) update(*S) { m++ }
func TestHelpers() {
	table(0)
	direct(nil)
	pass(indirect)
	generic(nil, 1)
	worker(0).update(nil)
	st.Compile(func(s *S) { n++ })
}
`
	pkg, err := loadOverlay(meta, []string{file}, map[string][]byte{file: []byte(source)})
	if err != nil {
		t.Fatal(err)
	}
	s := newScope(pkg)
	if !slices.Contains(s.initUsers[pkg.Var("g")], pkg.Func("initialize")) {
		t.Error("missed initializer")
	}
	for _, name := range []string{"h", "k", "l", "m", "active", "activeArray", "unknown"} {
		if len(s.preRunUsers[pkg.Var(name)]) == 0 {
			t.Errorf("missed write to %s", name)
		}
	}
	for _, name := range []string{"inactive", "closure"} {
		if len(s.preRunUsers[pkg.Var(name)]) != 0 {
			t.Errorf("followed unread setup writing %s", name)
		}
	}
	if len(s.preRunUsers[pkg.Var("n")]) != 0 {
		t.Error("followed the setup passed to Compile")
	}
}

func globalsPackage(t *testing.T, src string) *ssa.Package {
	t.Helper()
	meta, err := gosource.List("internal/modeltest")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(meta.Dir, "globals_test.go")
	pkg, err := loadOverlay(meta, []string{file}, map[string][]byte{file: []byte(src)})
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func TestGenericGlobalReceiver(t *testing.T) {
	pkg := globalsPackage(t, `package modeltest
import st "github.com/loov/schedtest"
type Counter[T any] struct{ n int }
func (c *Counter[T]) Inc(){ c.n++ }
func (c *Counter[T]) Read() Counter[T] { return *c }
type Ints = Counter[int]
var c Ints
func TestRead(){_ = c.Read()}
func original(){}
func replacement(){}
func setup(s *st.Scenario){
    s.Go("actor",func(a *st.Actor){ c.Inc(); original() })
}
`)
	for _, cfg := range []ModelConfig{{}, {Replace: map[string]string{"modeltest.original": "replacement"}}} {
		if _, err := analyze(pkg.Func("setup"), cfg); err != nil {
			t.Error(err)
		}
	}
}

func TestReflectTypeWriters(t *testing.T) {
	pkg := globalsPackage(t, `package modeltest
import ("reflect"; "fmt")
var ch, in, out, field, printed int
type C int
type I int
type O int
type F int
type P int
func (*C) Touch() { ch++ }
func (*I) Touch() { in++ }
func (*O) Touch() { out++ }
func (*F) Touch() { field++ }
func (*P) Touch() { printed++ }
type private[T any] struct{ value T; next *private[T] }
func touch(t reflect.Type) { reflect.New(t).MethodByName("Touch").Call(nil) }
func TestReflect() {
	touch(reflect.TypeFor[chan C]().Elem())
	touch(reflect.TypeOf((func(I))(nil)).In(0))
	touch(reflect.TypeFor[func() O]().Out(0))
	touch(reflect.TypeOf(private[F]{}).Field(0).Type)
	_ = fmt.Sprint(private[P]{})
}
`)
	s := newScope(pkg)
	for _, name := range []string{"ch", "in", "out", "field"} {
		if len(s.preRunUsers[pkg.Var(name)]) == 0 {
			t.Errorf("missed write to %s", name)
		}
	}
	if len(s.preRunUsers[pkg.Var("printed")]) != 0 {
		t.Error("followed pointer methods on formatted fields")
	}
}
