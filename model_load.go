package schedtest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// loader shares a file set and importer across local packages. The
// reachability walk decides which dependencies need SSA bodies.
type loader struct {
	overlay           map[string][]byte
	dir, module, root string
	prog              *ssa.Program
	exports           types.Importer
	local             map[string]*ssa.Package
}

// loadPackage loads the selected files as a single SSA package for scenario
// analysis.
func loadPackage(meta gosource.Package, paths []string) (*ssa.Package, error) {
	return loadOverlay(meta, paths, nil)
}

func loadOverlay(meta gosource.Package, paths []string, overlay map[string][]byte) (*ssa.Package, error) {
	l := &loader{dir: meta.Dir, root: meta.ImportPath, prog: ssa.NewProgram(token.NewFileSet(), ssa.InstantiateGenerics|ssa.GlobalDebug), local: map[string]*ssa.Package{}}
	if len(overlay) > 0 {
		l.overlay = make(map[string][]byte, len(overlay))
		for name, src := range overlay {
			if !filepath.IsAbs(name) {
				name = filepath.Join(meta.Dir, name)
			}
			name = filepath.Clean(name)
			if _, exists := l.overlay[name]; exists {
				return nil, fmt.Errorf("model: duplicate overlay for %s", name)
			}
			l.overlay[name] = src
		}
	}
	if meta.Module != nil {
		l.module = meta.Module.Path
	}
	root, err := l.check("", paths)
	if err != nil {
		return nil, err
	}
	for name := range l.overlay {
		return nil, fmt.Errorf("model: overlay file not loaded: %s", name)
	}
	root.Build()
	return root, nil
}

// Import resolves an import in the same type universe as the scenario.
func (l *loader) Import(path string) (*types.Package, error) {
	if pkg := l.local[path]; pkg != nil {
		return pkg.Pkg, nil
	}
	// The linear driver registers actors in the caller's scenario. Its
	// generic body must be available even across a module boundary.
	driver := path == "github.com/loov/schedtest/linear"
	local := l.module != "" && (path == l.module || strings.HasPrefix(path, l.module+"/"))
	if driver || local && path != "github.com/loov/schedtest" {
		meta, err := gosource.Resolve(l.dir, path)
		if err != nil {
			return nil, err
		}
		if driver || meta.Module != nil && meta.Module.Path == l.module {
			if len(meta.CgoFiles) > 0 || len(meta.GoFiles) == 0 {
				return nil, fmt.Errorf("model: cannot load Go source for %s", path)
			}
			var paths []string
			for _, file := range meta.GoFiles {
				paths = append(paths, filepath.Join(meta.Dir, file))
			}
			pkg, err := l.check(path, paths)
			if err != nil {
				return nil, err
			}
			l.local[path] = pkg
			return pkg.Pkg, nil
		}
	}
	return l.exports.Import(path)
}

// check parses and type-checks a package before creating its SSA
// representation.
func (l *loader) check(path string, paths []string) (*ssa.Package, error) {
	fs := l.prog.Fset
	var files []*ast.File
	for _, path := range paths {
		var source any
		if data, ok := l.overlay[path]; ok {
			source = data
			delete(l.overlay, path)
		}
		file, err := parser.ParseFile(fs, path, source, parser.SkipObjectResolution)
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

	if path == "" {
		path = files[0].Name.Name
		// A scenario in schedtest itself must resolve the same Scenario
		// and Actor methods as an external test importing the package.
		if l.root == "github.com/loov/schedtest" && path == "schedtest" {
			path = l.root
		}
		l.exports = gosource.Importer(l.dir, fs, files)
	}
	cfg := types.Config{Importer: l}
	pkg, err := cfg.Check(path, fs, files, info)
	if err != nil {
		return nil, err
	}
	for _, imp := range pkg.Imports() {
		if l.prog.Package(imp) == nil {
			l.prog.CreatePackage(imp, nil, nil, true)
		}
	}
	return l.prog.CreatePackage(pkg, files, info, true), nil
}

// buildPackage builds a dependency's bodies when analysis first needs one of
// its functions.
func buildPackage(fn *ssa.Function) {
	if fn != nil && fn.Pkg != nil {
		fn.Pkg.Build()
	}
}

// boundary matches a method with a replacement function that takes the
// receiver first.
func boundary(fn *ssa.Function) (string, *types.Signature) {
	key := fn.Pkg.Pkg.Path()
	sig := fn.Signature
	if r := sig.Recv(); r != nil {
		typ := r.Type()
		if p, ok := typ.(*types.Pointer); ok {
			typ = p.Elem()
		}
		key += "." + typ.(*types.Named).Obj().Name()
		args := []*types.Var{r}
		for v := range sig.Params().Variables() {
			args = append(args, v)
		}
		sig = types.NewSignatureType(nil, nil, nil, types.NewTuple(args...), sig.Results(), sig.Variadic())
	}
	return key + "." + fn.Name(), sig
}
