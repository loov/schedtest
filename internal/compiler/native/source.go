// Package native adds scheduling gates at native method calls.
package native

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"

	"github.com/loov/schedtest/internal/gosource"
)

type source struct {
	fs        *token.FileSet
	info      types.Info
	pkg       *types.Package
	files     []*ast.File
	gates     map[*token.File]bool
	functions map[*types.Func]*ast.FuncDecl
	importer  types.Importer
	locals    []types.Type
}

// diagnostic carries a source error out of a nested compiler pass.
type diagnostic string

// fail stops generation with a diagnostic at n's source position.
func (s *source) fail(n ast.Node, msg string) {
	panic(diagnostic(fmt.Sprintf("%v: %s", s.fs.Position(n.Pos()), msg)))
}

// schedtestPointer matches a pointer to a schedtest declaration even
// when an alias names the pointer or its element.
func schedtestPointer(t types.Type, name string) bool {
	ptr, ok := types.Unalias(t).(*types.Pointer)
	if !ok {
		return false
	}
	elem, ok := types.Unalias(ptr.Elem()).(*types.Named)
	if !ok {
		return false
	}
	pkg := elem.Obj().Pkg()
	return pkg != nil && pkg.Path() == "github.com/loov/schedtest/internal/search" && pkg.Scope().Lookup(name) == elem.Obj()
}

// typeOf returns the type of x without aliases, since generated code names
// types such as sync.Mutex directly. Lowering reads types through it so an
// expression go/types left untyped, such as the blank identifier, fails at
// its position instead of crashing.
func (s *source) typeOf(x ast.Expr) types.Type {
	t := s.info.TypeOf(x)
	if t == nil {
		s.fail(x, "unsupported expression "+types.ExprString(x))
	}
	return types.Unalias(t)
}

func catchDiagnostic(err *error) {
	if e := recover(); e != nil {
		if d, ok := e.(diagnostic); ok {
			*err = fmt.Errorf("%s", d)
			return
		}
		panic(e)
	}
}

// rewrite type checks the selected package before analyzing calls through
// methods, function values and interfaces.
func rewrite(build gosource.Build, inputs []input, dir string) (edits map[string][]byte, err error) {
	defer catchDiagnostic(&err)
	s := &source{fs: token.NewFileSet(), functions: make(map[*types.Func]*ast.FuncDecl)}
	s.gates = make(map[*token.File]bool)
	for _, src := range inputs {
		f, err := parser.ParseFile(s.fs, src.name, src.data, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		s.files = append(s.files, f)
		if src.gates {
			s.gates[s.fs.File(f.Pos())] = true
		}
	}
	s.info = types.Info{
		Defs:       make(map[*ast.Ident]types.Object),
		Uses:       make(map[*ast.Ident]types.Object),
		Types:      make(map[ast.Expr]types.TypeAndValue),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
		Instances:  make(map[*ast.Ident]types.Instance),
		Scopes:     make(map[ast.Node]*types.Scope),
		Implicits:  make(map[ast.Node]types.Object),
	}
	s.importer = build.Importer(dir, s.fs, s.files)
	sizes, err := build.Sizes(dir)
	if err != nil {
		return nil, err
	}
	cfg := types.Config{Importer: s.importer, Sizes: sizes}
	s.pkg, err = cfg.Check("./"+s.files[0].Name.Name, s.fs, s.files, &s.info)
	if err != nil {
		return nil, err
	}
	for _, file := range s.files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				if obj, ok := s.info.Defs[fn.Name].(*types.Func); ok {
					s.functions[obj] = fn
				}
			}
		}
	}
	edits = make(map[string][]byte)
	reach := s.nativeReach()
	for i, f := range s.files {
		if inputs[i].gates {
			edits[inputs[i].name] = reach.nativeCalls(f, inputs[i].data)
		}
	}
	return edits, nil
}

// builtin checks the callee's identity so a shadowed name cannot select a
// built-in.
func (s *source) builtin(call *ast.CallExpr, name string) bool {
	id, ok := ast.Unparen(call.Fun).(*ast.Ident)
	return ok && s.info.Uses[id] == types.Universe.Lookup(name)
}

// position formats a source site using the file's base name and line number.
func (s *source) position(n ast.Node) string {
	pos := s.fs.Position(n.Pos())
	return fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
}

// basicValue accepts integer, boolean and string values, including named
// types.
func basicValue(t types.Type) bool {
	method, _ := scalarEncoding(t)
	return method != ""
}

// scalarEncoding returns the State method and conversion for a basic value.
func scalarEncoding(t types.Type) (method, cast string) {
	if b, ok := t.Underlying().(*types.Basic); ok {
		switch {
		case b.Info()&types.IsBoolean != 0:
			return "Bool", "bool"
		case b.Info()&types.IsInteger != 0:
			return "Uint64", "uint64"
		case b.Info()&types.IsString != 0:
			return "String", "string"
		}
	}
	return "", ""
}

// callee returns the function a call expression names, if any.
func callee(info types.Info, fun ast.Expr) (*types.Func, bool) {
	id := calleeName(info, fun)
	fn, ok := info.Uses[id].(*types.Func)
	return fn, ok
}

// calleeName returns the identifier that names the function in a call
// expression, or nil.
func calleeName(info types.Info, fun ast.Expr) *ast.Ident {
	switch f := ast.Unparen(fun).(type) {
	case *ast.IndexExpr:
		if info.Types[f.Index].IsType() {
			return calleeName(info, f.X)
		}
	case *ast.IndexListExpr:
		return calleeName(info, f.X)
	case *ast.SelectorExpr:
		return f.Sel
	case *ast.Ident:
		return f
	}
	return nil
}

// inspect calls visit for each node of the package's source files with its
// ancestors.
func (p *source) inspect(visit func(n ast.Node, stack []ast.Node)) {
	for _, file := range p.files {
		ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
			visit(n, stack)
			return true
		})
	}
}

// pointee returns the type that t points to, or t itself.
func pointee(t types.Type) types.Type {
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		return ptr.Elem()
	}
	return t
}

// use is what the code around an expression does with it.
type use int

const (
	read    use = iota // evaluates it, or selects something in it
	set                // stores into it
	pointed            // takes its address
)

// outerParens includes any surrounding parentheses in x.
func outerParens(x ast.Expr, stack []ast.Node) (ast.Expr, []ast.Node) {
	for {
		paren, ok := stack[len(stack)-1].(*ast.ParenExpr)
		if !ok {
			return x, stack
		}
		x, stack = paren, stack[:len(stack)-1]
	}
}

// useOf classifies a use of x and returns the ancestors above parentheses.
func useOf(x ast.Expr, stack []ast.Node) (use, []ast.Node) {
	x, stack = outerParens(x, stack)
	switch parent := stack[len(stack)-1].(type) {
	case *ast.AssignStmt:
		if slices.Contains(parent.Lhs, x) {
			return set, stack
		}
	case *ast.RangeStmt:
		if parent.Key == x || parent.Value == x {
			return set, stack
		}
	case *ast.UnaryExpr:
		if parent.Op == token.AND {
			return pointed, stack
		}
	}
	return read, stack
}
