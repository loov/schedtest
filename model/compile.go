// Package model explores Go methods called by schedtest scenarios.
// It interprets methods on copied state, with scheduling points at locks,
// condition waits, explicit actor steps and timer callbacks.
package model

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// Test loads the current package's source, including its tests. The
// scenario can be named or inline. Allocate all shared data in setup.
func Test(t *testing.T, scenario func(*schedtest.Scenario), options ...schedtest.Option) schedtest.Stats {
	t.Helper()
	plan, err := Compile(scenario)
	if err != nil {
		t.Fatal(err)
	}
	return search(t, plan, options)
}
func search(t *testing.T, plan schedtest.Machine[State], options []schedtest.Option) schedtest.Stats {
	t.Helper()
	var opts schedtest.Options
	for _, o := range options {
		o(&opts)
	}
	if opts.Replay {
		t.Fatal("model: use a schedule to replay a copied execution")
	}
	return plan.Search(t, opts)
}

// Compile builds a machine for a scenario in the current package.
// Each State belongs to its machine.
func Compile(scenario func(*schedtest.Scenario)) (schedtest.Machine[State], error) {
	return Config{}.Compile(scenario)
}

// Config controls compilation. Its zero value uses optimized state storage.
type Config struct {
	// Reference keeps a separate full copy of every visited prefix.
	Reference bool
	// Compare checks the optimized runner against the reference on each
	// prefix. Both modes are intended for small, bounded scenarios.
	Compare bool
	// Replace maps an external function such as "strconv.Itoa" to the
	// name of a same-package function with an identical signature.
	Replace map[string]string
}

// Compile builds a machine using this configuration.
func (cfg Config) Compile(scenario func(*schedtest.Scenario)) (schedtest.Machine[State], error) {
	return cfg.compile(scenario, reflect.Value{})
}

func (cfg Config) compile(scenario any, input reflect.Value) (machine schedtest.Machine[State], err error) {
	defer func() {
		if e := recover(); e != nil {
			err = fmt.Errorf("model: %v", e)
		}
	}()
	fn := runtime.FuncForPC(reflect.ValueOf(scenario).Pointer())
	if fn == nil {
		return machine, fmt.Errorf("model: missing scenario")
	}
	source, line := fn.FileLine(fn.Entry())
	source = filepath.Clean(source)
	if !filepath.IsAbs(source) {
		// With -trimpath the runtime reports an import path. Go runs
		// tests in their package directory.
		source, err = filepath.Abs(filepath.Base(source))
		if err != nil {
			return machine, err
		}
	}
	name := fn.Name()[strings.LastIndexByte(fn.Name(), '.')+1:]
	dir := filepath.Dir(source)
	list, _ := directories.LoadOrStore(dir, sync.OnceValues(func() (gosource.Package, error) { return gosource.List(dir) }))
	inputs, err := list.(func() (gosource.Package, error))()
	if err != nil {
		return machine, err
	}
	paths, err := inputs.TestFiles(filepath.Base(source))
	if err != nil {
		return machine, err
	}
	// Share the package's immutable IR across tests. The state table and
	// all execution data belong to an individual invocation of Compile.
	cacheKey := strings.Join(paths, "\x00")
	load, _ := packages.LoadOrStore(cacheKey, sync.OnceValues(func() (*ssa.Package, error) {
		return loadPackage(dir, paths)
	}))
	pkg, err := load.(func() (*ssa.Package, error))()
	if err != nil {
		return machine, err
	}
	root := pkg.Func(name)
	if root == nil || pkg.Prog.Fset.Position(root.Pos()).Line != line {
		root = inline(pkg, source, line, reflect.TypeOf(scenario).NumIn())
	}
	if root == nil || pkg.Prog.Fset.Position(root.Pos()).Filename != source {
		return machine, fmt.Errorf("model: cannot locate scenario at %s:%d (check that the test binary matches the source)", source, line)
	}
	for _, free := range root.FreeVars {
		if testHandle(free.Type()) {
			continue
		}
		return machine, fmt.Errorf("model: move captured variable %s into scenario setup", free.Name())
	}
	if cfg.Reference && cfg.Compare {
		return machine, fmt.Errorf("model: choose either reference or comparison mode")
	}
	a, err := analyze(root, cfg)
	if err != nil {
		return machine, err
	}
	a.input = input
	return build(root, cfg, a), nil
}

var directories, packages sync.Map

func inline(pkg *ssa.Package, source string, line, arity int) *ssa.Function {
	var root *ssa.Function
	var visit func(*ssa.Function)
	visit = func(fn *ssa.Function) {
		for _, child := range fn.AnonFuncs {
			pos := pkg.Prog.Fset.Position(child.Pos())
			params := child.Signature.Params()
			if pos.Filename == source && pos.Line == line && params.Len() == arity &&
				params.At(0).Type().String() == "*github.com/loov/schedtest.Scenario" {
				if root != nil {
					panic("put each scenario on its own line")
				}
				root = child
			}
			visit(child)
		}
	}
	for _, member := range pkg.Members {
		if fn, ok := member.(*ssa.Function); ok {
			visit(fn)
		}
	}
	return root
}

func loadPackage(dir string, paths []string) (*ssa.Package, error) {
	fs := token.NewFileSet()
	var files []*ast.File
	for _, path := range paths {
		file, err := parser.ParseFile(fs, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Instances:  map[*ast.Ident]types.Instance{},
		Scopes:     map[ast.Node]*types.Scope{},
		Implicits:  map[ast.Node]types.Object{},
	}
	cfg := types.Config{Importer: gosource.Importer(dir, fs)}
	pkg, err := cfg.Check(files[0].Name.Name, fs, files, info)
	if err != nil {
		return nil, err
	}
	prog := ssa.NewProgram(fs, ssa.InstantiateGenerics|ssa.GlobalDebug)
	for _, p := range pkg.Imports() {
		prog.CreatePackage(p, nil, nil, true)
	}
	main := prog.CreatePackage(pkg, files, info, true)
	main.Build()
	return main, nil
}

// These operands depend only on the instruction and its Go types.
type operands struct {
	call                string
	dst                 int
	offset, size, total word
}

type function struct {
	keep     []*registerLayout
	fast     []instruction
	literals []word
	id       word
	fn       *ssa.Function
	code     []ssa.Instruction
	ops      []operands
	live     [][]uint64
	names    []string
	types    []types.Type
	slots    map[ssa.Value]int
	start    map[*ssa.BasicBlock]int
}

func (p *program) function(fn *ssa.Function) *function {
	if impl := p.replacements[fn]; impl != nil {
		fn = impl
	}
	if f := p.funcs[fn]; f != nil {
		return f
	}
	if len(fn.Blocks) == 0 {
		panic("unsupported external call " + fn.String())
	}
	f := &function{id: word(len(p.list)), fn: fn, slots: map[ssa.Value]int{}, start: map[*ssa.BasicBlock]int{}}
	p.funcs[fn] = f
	p.list = append(p.list, f)
	for _, v := range fn.FreeVars {
		f.slots[v] = len(f.slots)
	}
	for _, v := range fn.Params {
		f.slots[v] = len(f.slots)
	}
	for _, block := range fn.Blocks {
		f.start[block] = len(f.code)
		for _, ins := range block.Instrs {
			f.code = append(f.code, ins)
			if v, ok := ins.(ssa.Value); ok {
				f.slots[v] = len(f.slots)
			}
		}
	}
	f.types = make([]types.Type, len(f.slots))
	for value, i := range f.slots {
		f.types[i] = value.Type()
	}
	f.sourceNames()
	f.liveness()
	// Source references supply names only. Keep them out of the
	// instruction stream and the per-transition instruction budget.
	src, dst := 0, 0
	for _, block := range fn.Blocks {
		f.start[block] = dst
		for _, ins := range block.Instrs {
			if _, debug := ins.(*ssa.DebugRef); !debug {
				f.code[dst] = ins
				f.live[dst] = f.live[src]
				dst++
			}
			src++
		}
	}
	f.live = f.live[:dst]
	f.code = f.code[:dst]
	f.ops = make([]operands, len(f.code))
	for pc, ins := range f.code {
		op := &f.ops[pc]
		if v, ok := ins.(ssa.Value); ok {
			op.dst = f.slots[v]
		}
		switch i := ins.(type) {
		case ssa.CallInstruction:
			if fn := i.Common().StaticCallee(); p.replacements[fn] == nil {
				op.call = intrinsic(fn)
			}
		case *ssa.FieldAddr:
			elem := i.X.Type().Underlying().(*types.Pointer).Elem()
			st := elem.Underlying().(*types.Struct)
			if special(elem) != "sync.Cond" || st.Field(i.Field).Name() != "L" {
				op.offset = offset(st, i.Field)
			}
		case *ssa.Field:
			op.offset = offset(i.X.Type().Underlying().(*types.Struct), i.Field)
			op.size, op.total = width(i.Type()), width(i.X.Type())
		case *ssa.Index:
			op.size, op.total = width(i.Type()), width(i.X.Type())
		}
	}
	if !p.reference {
		p.lower(f)
	}
	return f
}
