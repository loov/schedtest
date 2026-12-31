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
import "github.com/loov/schedtest"
var g, h, k, l, m, n int
var inactive, closure, active, activeArray, unknown int
func unused(*schedtest.Scenario) { inactive++ }
func used(*schedtest.Scenario) { active++ }
func maybe(*schedtest.Scenario) { unknown++ }
func table(i int) {
	fs := []func(*schedtest.Scenario){unused, used}
	pass(fs[1])
	type setup func(*schedtest.Scenario)
	a := [...]setup{func(*schedtest.Scenario){ closure += i }, func(*schedtest.Scenario){ activeArray += i }}
	pass(a[1])
	other := []func(*schedtest.Scenario){maybe, used}
	pass(other[i])
}
func init() { initialize(nil) }
func initialize(*schedtest.Scenario) { g++ }
func direct(*schedtest.Scenario) { h++ }
func pass(f func(*schedtest.Scenario)) { f(nil) }
func indirect(*schedtest.Scenario) { k++ }
func generic[T any](*schedtest.Scenario, T) { l++ }
type worker int
func (worker) update(*schedtest.Scenario) { m++ }
func TestHelpers() {
	table(0)
	direct(nil)
	pass(indirect)
	generic(nil, 1)
	worker(0).update(nil)
	schedtest.Compile(func(s *schedtest.Scenario) { n++ })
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
	meta, err := (gosource.Build{Flags: []string{"-tags="}}).List("internal/modeltest")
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
import "github.com/loov/schedtest"
type Counter[T any] struct{ n int }
func (c *Counter[T]) Inc(){ c.n++ }
func (c *Counter[T]) Read() Counter[T] { return *c }
var c Counter[int]
func TestRead(){_ = c.Read()}
func original(){}
func replacement(){}
func setup(s *schedtest.Scenario){
    s.Go("actor",func(a *schedtest.Actor){ c.Inc(); original() })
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

func TestEscapingScenarioCallbacks(t *testing.T) {
	pkg := globalsPackage(t, `package modeltest
import (
	"fmt"
	"reflect"
	"github.com/loov/schedtest"
)
type setup func(*schedtest.Scenario)
var direct, captured, forwarded, linked, opaque, compiled, printed int
func preset(*schedtest.Scenario) { direct++ }
func through(*schedtest.Scenario) { forwarded++ }
func global(*schedtest.Scenario) { linked++ }
var stored = global
func outside(*schedtest.Scenario) { opaque++ }
func external(func(*schedtest.Scenario))
func expose(f func(*schedtest.Scenario)) { reflect.ValueOf(f).Call([]reflect.Value{reflect.ValueOf((*schedtest.Scenario)(nil))}) }
func TestReflect() {
	arg := []reflect.Value{reflect.ValueOf((*schedtest.Scenario)(nil))}
	reflect.ValueOf(preset).Call(arg)
	reflect.ValueOf(setup(func(*schedtest.Scenario){ captured += len(arg) })).Call(arg)
	expose(through)
	reflect.ValueOf(stored).Call(arg)
	external(outside)
	schedtest.Compile(func(*schedtest.Scenario){ compiled++ })
	_ = fmt.Sprint(func(*schedtest.Scenario){ printed++ })
}
`)
	s := newScope(pkg)
	for _, name := range []string{"direct", "captured", "forwarded", "linked", "opaque"} {
		if len(s.preRunUsers[pkg.Var(name)]) == 0 {
			t.Errorf("missed write to %s", name)
		}
	}
	for _, name := range []string{"compiled", "printed"} {
		if len(s.preRunUsers[pkg.Var(name)]) != 0 {
			t.Errorf("followed callback writing %s", name)
		}
	}
}

func TestSetupIdentity(t *testing.T) {
	pkg := globalsPackage(t, `package modeltest
import ("reflect"; "github.com/loov/schedtest")
var named, table, generic, called int
func preset(*schedtest.Scenario) { named++ }
func withCase(*schedtest.Scenario, int) { generic++ }
func identity(v any) uintptr { return reflect.ValueOf(v).Pointer() }
func key(f func(*schedtest.Scenario)) uintptr { return identity(f) }
func TestIdentity() {
	_ = key(preset)
	for _, f := range []func(*schedtest.Scenario){func(*schedtest.Scenario){ table++ }} {
		_ = identity(f)
		schedtest.Compile(f)
	}
	schedtest.CompileCase(1, withCase)
	v := reflect.ValueOf(func(*schedtest.Scenario){called++})
	_ = v.Pointer()
	v.Call([]reflect.Value{reflect.ValueOf((*schedtest.Scenario)(nil))})
}
`)
	s := newScope(pkg)
	for _, name := range []string{"named", "table", "generic"} {
		if len(s.preRunUsers[pkg.Var(name)]) != 0 {
			t.Errorf("followed setup writing %s", name)
		}
	}
	if len(s.preRunUsers[pkg.Var("called")]) == 0 {
		t.Error("missed callback used for more than its code pointer")
	}
}

func TestVariantOwnerCallback(t *testing.T) {
	for _, tc := range []struct {
		name, use string
		called    bool
	}{
		{"register", "", false},
		{"read", "invoke(v[0].Owner)", true},
		{"reflect", "invoke(reflect.ValueOf(v[0]).Field(0).Interface())", true},
		{"opaque", "external(v)", true},
		{"convert", "type variant schedtest.TestVariant; invoke(variant(v[0]).Owner)", true},
		{"init", "invoke(initial.Owner)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pkg := globalsPackage(t, `package modeltest
import ("reflect"; "github.com/loov/schedtest")
var n int
var initial = schedtest.TestVariant{Owner:func(*schedtest.Scenario){ initialOnly++ }}
var initialOnly int
type variants []schedtest.TestVariant
func (v *variants) add(x any) { *v = append(*v, schedtest.TestVariant{Owner:x}) }
func external(variants)
func invoke(f any) { reflect.ValueOf(f).Call([]reflect.Value{reflect.ValueOf((*schedtest.Scenario)(nil))}) }
func update(*schedtest.Scenario){ n++ }
func TestMain() {
	var v variants
	for _, setup := range []func(*schedtest.Scenario){update} {
		v.add(setup)
	}
	`+tc.use+`
	schedtest.CompiledTestMain(v)
}
`)
			s := newScope(pkg)
			name := "n"
			if tc.name == "init" || !tc.called {
				if called := len(s.preRunUsers[pkg.Var("initialOnly")]) != 0; called != tc.called {
					t.Errorf("host can call initial owner = %v, want %v", called, tc.called)
				}
			}
			if tc.name == "init" {
				return
			}
			if called := len(s.preRunUsers[pkg.Var(name)]) != 0; called != tc.called {
				t.Errorf("host can call setup = %v, want %v", called, tc.called)
			}
		})
	}
}

// The host builds its variant table in files excluded from the compiled
// child. Analyze the host even when this test runs under schedtest_ssa.
func TestHostSetupOwners(t *testing.T) {
	meta, err := (gosource.Build{Flags: []string{"-tags="}}).List("internal/modeltest")
	if err != nil {
		t.Fatal(err)
	}
	files, err := meta.TestFiles("boundary_test.go")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := loadPackage(meta, files)
	if err != nil {
		t.Fatal(err)
	}
	s := newScope(pkg)
	for _, name := range []string{"setupMap", "setupCount", "printedCount", "loggedCount", "keptSlot", "packageSlots", "orderShared"} {
		g := pkg.Var(name)
		if g == nil {
			t.Errorf("missing global %s", name)
		} else if users := s.preRunUsers[g]; len(users) != 0 {
			t.Errorf("unexpected host users of %s: %v", name, users)
		}
	}
	for _, fn := range append(slices.Clone(pkg.Func("TestNativeGlobal").AnonFuncs), pkg.Func("countNativeAttempts")) {
		if _, err := analyze(fn, ModelConfig{}); err != nil {
			t.Errorf("%v: %v", fn, err)
		}
	}
}
