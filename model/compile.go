// Package model explores the Go source of a named schedtest scenario.
// It interprets methods on copied state, with scheduling points at locks,
// condition waits, explicit actor steps and timer callbacks.
package model

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// Test loads the current package's source, including its tests. The
// scenario must be a named function, with its setup inside the function.
func Test(t *testing.T, scenario func(*schedtest.Scenario), options ...schedtest.Option) schedtest.Stats {
	t.Helper()
	plan, err := Compile(scenario)
	if err != nil {
		t.Fatal(err)
	}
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
func Compile(scenario func(*schedtest.Scenario)) (machine schedtest.Machine[State], err error) {
	defer func() {
		if e := recover(); e != nil {
			err = fmt.Errorf("model: %v", e)
		}
	}()
	fn := runtime.FuncForPC(reflect.ValueOf(scenario).Pointer())
	if fn == nil {
		return machine, fmt.Errorf("model: missing scenario")
	}
	source, _ := fn.FileLine(fn.Entry())
	name := fn.Name()[strings.LastIndexByte(fn.Name(), '.')+1:]
	root, err := load(source, name)
	if err != nil {
		return machine, err
	}
	return build(root), nil
}

func load(source, name string) (*ssa.Function, error) {
	fs := token.NewFileSet()
	dir := filepath.Dir(source)
	paths, err := compiler.PackageFiles(dir, filepath.Base(source))
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, path := range paths {
		file, err := parser.ParseFile(fs, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}, Instances: map[*ast.Ident]types.Instance{}, Scopes: map[ast.Node]*types.Scope{}, Implicits: map[ast.Node]types.Object{}}
	cfg := types.Config{Importer: importer.ForCompiler(fs, "gc", func(path string) (io.ReadCloser, error) { return compiler.ExportData(dir, path) })}
	pkg, err := cfg.Check(files[0].Name.Name, fs, files, info)
	if err != nil {
		return nil, err
	}
	prog := ssa.NewProgram(fs, ssa.InstantiateGenerics)
	for _, p := range pkg.Imports() {
		prog.CreatePackage(p, nil, nil, true)
	}
	main := prog.CreatePackage(pkg, files, info, true)
	main.Build()
	root := main.Func(name)
	if root == nil || filepath.Base(fs.Position(root.Pos()).Filename) != filepath.Base(source) {
		return nil, fmt.Errorf("model: expected a named scenario in %s", source)
	}
	return root, nil
}

type function struct {
	id    word
	fn    *ssa.Function
	code  []ssa.Instruction
	slots map[ssa.Value]int
	start map[*ssa.BasicBlock]int
}

func (p *program) function(fn *ssa.Function) *function {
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
	return f
}
