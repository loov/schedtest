package compiler

import (
	"errors"
	"go/ast"
	"go/build/constraint"
	constantvalue "go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strconv"
)

// arch32 lists the architectures whose int has 32 bits.
var arch32 = []string{"386", "arm", "mips", "mipsle"}

// useOperands follows the declarations behind a folded expression. The
// length of an array or the size of a value can depend on a type several
// declarations away from the expression that gets folded.
func (s *source) useOperands(n ast.Node) {
	ast.Inspect(n, func(n ast.Node) bool {
		x, ok := n.(ast.Expr)
		if tv := s.info.Types[x]; ok && tv.IsValue() && tv.Value == nil {
			if t, ok := types.Unalias(pointee(tv.Type)).(*types.Named); ok {
				s.useForeign(t.Obj())
			}
		}
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		obj := s.info.Uses[id]
		if obj != nil && obj.Pkg() == s.pkg {
			s.use(obj.Pos())
		}
		if foldedOperand(obj) {
			if obj.Pkg() != s.pkg {
				s.useForeign(obj)
			} else if !s.operands[obj] {
				if s.operands == nil {
					s.operands = map[types.Object]bool{}
				}
				s.operands[obj] = true
				if decl := s.declaration(obj); decl != nil {
					s.useOperands(decl)
				}
			}
		}
		return true
	})
}

// A variable or function result can supply a constant length, size, offset or
// alignment even when its type has no name.
func foldedOperand(obj types.Object) bool {
	switch obj := obj.(type) {
	case *types.Const, *types.TypeName, *types.Func:
		return true
	case *types.Var:
		return obj.Pkg() != nil && obj.Parent() == obj.Pkg().Scope()
	}
	return false
}

// useForeign records a declaration of another package that supplies
// a value layout or an operand of a folded expression.
func (s *source) useForeign(obj types.Object) {
	if obj.Pkg() != nil && obj.Pkg() != types.Unsafe && obj.Pkg() != s.pkg {
		s.foreign = append(s.foreign, obj)
	}
}

// platform returns the constraints under which the folded constants keep
// their values: those of the files in other packages that declare them, and
// the size of int if a value depends on it.
func (s *source) platform() ([]constraint.Expr, error) {
	if len(s.folded) == 0 && len(s.foreign) == 0 {
		return nil, nil
	}
	wide := s.sizes.Sizeof(types.Typ[types.Int]) == 8
	r := resized{source: s, sizes: types.SizesFor("gc", "386"), packages: map[string]*resizedPackage{}, seen: map[types.Object]bool{}}
	if !wide {
		r.sizes = types.SizesFor("gc", "amd64")
	}
	needs := map[string]bool{}
	for _, obj := range s.foreign {
		needs[obj.Pkg().Path()] = true
	}
	files := slices.DeleteFunc(slices.Clone(s.files), func(f *ast.File) bool { return s.generated[f] })
	other := r.check(s.pkg.Path(), files, needs, false)
	for _, obj := range s.foreign {
		r.visit(obj)
	}
	if r.err != nil {
		return nil, r.err
	}
	for _, e := range s.folded {
		// An expression without a value there is an overflow, and the
		// package does not build.
		x, y := s.info.Types[e].Value, other.info.Types[e].Value
		if y == nil || y.Kind() == constantvalue.Unknown || x.ExactString() == y.ExactString() {
			continue
		}
		var narrow constraint.Expr
		for _, arch := range arch32 {
			tag := &constraint.TagExpr{Tag: arch}
			if narrow == nil {
				narrow = tag
			} else {
				narrow = &constraint.OrExpr{X: narrow, Y: tag}
			}
		}
		if wide {
			narrow = &constraint.NotExpr{X: narrow}
		}
		return append(r.parts, narrow), nil
	}
	return r.parts, nil
}

// resized type-checks the input again for a platform where int has another
// size. It reads the packages whose constants matter from source, because
// their export data holds the values for this platform.
type resized struct {
	*source
	sizes    types.Sizes
	packages map[string]*resizedPackage
	seen     map[types.Object]bool // declarations that visit handled
	parts    []constraint.Expr
	err      error
}

type resizedPackage struct {
	files []*ast.File
	types *types.Package
	info  types.Info
}

type importerFunc func(path string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }

// check type-checks files, taking the packages in needs from source. It
// ignores type errors, since the package need not build on that platform.
func (r *resized) check(path string, files []*ast.File, needs map[string]bool, declarations bool) *resizedPackage {
	pkg := &resizedPackage{files: files, info: types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}}
	cfg := types.Config{Sizes: r.sizes, FakeImportC: true, IgnoreFuncBodies: declarations, Error: func(error) {}}
	cfg.Importer = importerFunc(func(path string) (*types.Package, error) {
		if !needs[path] {
			return r.importer.Import(path)
		}
		pkg, err := r.load(path)
		if err != nil {
			r.err = errors.Join(r.err, err)
			return nil, err
		}
		return pkg.types, nil
	})
	pkg.types, _ = cfg.Check(path, r.fs, files, &pkg.info)
	return pkg
}

// load checks the declarations of an imported package.
func (r *resized) load(path string) (*resizedPackage, error) {
	if pkg := r.packages[path]; pkg != nil {
		return pkg, nil
	}
	listed, err := r.Build.Resolve(r.dir, path)
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	needs := map[string]bool{}
	for _, base := range slices.Concat(listed.GoFiles, listed.CgoFiles) {
		name := filepath.Join(listed.Dir, base)
		data, err := r.Build.ReadFile(name)
		if err != nil {
			return nil, err
		}
		file, err := parser.ParseFile(r.fs, name, data, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
		used := constantImports(file)
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil || path == "unsafe" || path == "C" || len(used) == 0 {
				continue
			}
			name := ""
			if spec.Name != nil {
				name = spec.Name.Name
			} else if pkg, err := r.importer.Import(path); err == nil {
				name = pkg.Name()
			}
			if used[name] {
				needs[path] = true
			}
		}
	}
	r.packages[path] = r.check(path, files, needs, true)
	return r.packages[path], nil
}

// constantImports returns imports that may supply constants or types
// used by a declaration, including types behind a size or array length.
func constantImports(file *ast.File) map[string]bool {
	names := map[string]bool{}
	collect := func(n ast.Node) {
		// A dot import can supply an unqualified name.
		names["."] = true
		ast.Inspect(n, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok {
					names[id.Name] = true
				}
			}
			return true
		})
	}
	for _, d := range file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok {
			collect(fn.Type)
			continue
		}
		d, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		if d.Tok == token.CONST || d.Tok == token.TYPE || d.Tok == token.VAR {
			collect(d)
		}
	}
	return names
}

// visit adds the constraints of the files that declare an operand
// and the ones it is made of.
func (r *resized) visit(original types.Object) {
	pkg := r.packages[original.Pkg().Path()]
	if pkg == nil || pkg.types == nil {
		return
	}
	// The declarations belong to a second type check. Resolve a method
	// on its own receiver, even if a package function has the same name.
	scope := pkg.types.Scope()
	obj := scope.Lookup(original.Name())
	if fn, ok := original.(*types.Func); ok && fn.Signature().Recv() != nil {
		recv, ok := types.Unalias(pointee(fn.Signature().Recv().Type())).(*types.Named)
		if !ok {
			return
		}
		base := scope.Lookup(recv.Obj().Name())
		if base == nil {
			return
		}
		obj, _, _ = types.LookupFieldOrMethod(base.Type(), true, pkg.types, original.Name())
	}
	if obj == nil || r.seen[obj] {
		return
	}
	r.seen[obj] = true
	for _, file := range pkg.files {
		decl := declaration(file, obj)
		if decl == nil {
			continue
		}
		parts, err := fileConstraint(r.fs.File(file.Package).Name(), file)
		if err != nil {
			r.err = errors.Join(r.err, err)
		}
		r.parts = append(r.parts, parts...)
		ast.Inspect(decl, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				if obj := pkg.info.Uses[id]; foldedOperand(obj) && obj.Pkg() != nil {
					r.visit(obj)
				}
			}
			return true
		})
	}
}
