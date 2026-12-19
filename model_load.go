package schedtest

import (
	"embed"
	"fmt"
	"go/ast"
	gobuild "go/build"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// loader shares a file set and importer across local packages. The
// reachability walk decides which dependencies need SSA bodies.
type loader struct {
	overlay           map[string][]byte
	dir, module, root string
	xtest             bool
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
	l.xtest = len(paths) > 0 && slices.Contains(meta.XTestGoFiles, filepath.Base(paths[0]))
	root, err := l.check("", paths, meta.Module)
	if err != nil {
		return nil, err
	}
	if len(l.overlay) > 0 {
		names := slices.Sorted(maps.Keys(l.overlay))
		return nil, fmt.Errorf("model: overlay replaces only files of the scenario package or its local imports, not %s", strings.Join(names, ", "))
	}
	if err := l.loadSyncModel(); err != nil {
		return nil, err
	}
	root.Build()
	return root, nil
}

// syncModelPath names the package of sync replacements in the program.
const syncModelPath = "github.com/loov/schedtest/internal/syncmodel"

//go:embed internal/syncmodel/*.go
var syncModelSource embed.FS

// loadSyncModel type-checks the sync replacements in the scenario's type
// universe, so that their sync types match the scenario's.
func (l *loader) loadSyncModel() error {
	entries, err := syncModelSource.ReadDir("internal/syncmodel")
	if err != nil {
		return err
	}
	if l.overlay == nil {
		l.overlay = map[string][]byte{}
	}
	var paths []string
	for _, e := range entries {
		name := "internal/syncmodel/" + e.Name()
		data, err := syncModelSource.ReadFile(name)
		if err != nil {
			return err
		}
		l.overlay[name] = data
		paths = append(paths, name)
	}
	_, err = l.check(syncModelPath, paths, nil)
	return err
}

// syncModel returns the function that runs in place of a sync function
// that returns a closure, or nil.
func syncModel(fn *ssa.Function) *ssa.Function {
	base := fn
	if orig := fn.Origin(); orig != nil {
		base = orig
	}
	if base.Pkg == nil || base.Pkg.Pkg.Path() != "sync" {
		return nil
	}
	model := fn.Prog.ImportedPackage(syncModelPath)
	if model == nil {
		return nil
	}
	if r := base.Signature.Recv(); r != nil {
		ptr, ok := r.Type().(*types.Pointer)
		if ok && special(ptr.Elem()) == "sync.RWMutex" && base.Name() == "RLocker" {
			return model.Func("RLocker")
		}
		if !ok || special(ptr.Elem()) != "sync.Map" {
			return nil
		}
		typ := types.NewPointer(model.Pkg.Scope().Lookup("Map").Type())
		return fn.Prog.MethodValue(types.NewMethodSet(typ).Lookup(model.Pkg, base.Name()))
	}
	var carrier string
	switch base.Name() {
	case "OnceFunc":
		return model.Func("OnceFunc")
	case "OnceValue":
		carrier = "ValueFunc"
	case "OnceValues":
		carrier = "ValuesFunc"
	default:
		return nil
	}
	typ, err := types.Instantiate(nil, model.Pkg.Scope().Lookup(carrier).Type(), fn.TypeArgs(), true)
	if err != nil {
		panic(err)
	}
	return fn.Prog.MethodValue(types.NewMethodSet(typ).Lookup(model.Pkg, "Once"))
}

// sourceLibrary lists standard packages written in plain Go that the
// interpreter runs from source. Their functions still fail compilation
// when they reach something the model lacks, such as reflection in
// sort.Slice.
var sourceLibrary = map[string]bool{
	"cmp":            true,
	"slices":         true,
	"maps":           true,
	"sort":           true,
	"container/heap": true,
	"container/list": true,
	"container/ring": true,
	"unicode/utf8":   true,
}

// Import resolves an import in the same type universe as the scenario.
func (l *loader) Import(path string) (*types.Package, error) {
	if pkg := l.local[path]; pkg != nil {
		return pkg.Pkg, nil
	}
	if sourceLibrary[path] {
		meta, err := gobuild.Import(path, "", 0)
		if err != nil {
			return nil, err
		}
		var paths []string
		for _, file := range meta.GoFiles {
			paths = append(paths, filepath.Join(meta.Dir, file))
		}
		pkg, err := l.check(path, paths, nil)
		if err != nil {
			return nil, err
		}
		l.local[path] = pkg
		return pkg.Pkg, nil
	}
	// Scenario helpers run inside the interpreter even across module boundaries.
	driver := path == "github.com/loov/schedtest/linear" || path == "github.com/loov/schedtest/transport"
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
			files := meta.GoFiles
			if l.xtest && path == l.root {
				// An external test sees the package with its
				// internal test files, such as export_test.go.
				files = slices.Concat(meta.GoFiles, meta.TestGoFiles)
			}
			var paths []string
			for _, file := range files {
				paths = append(paths, filepath.Join(meta.Dir, file))
			}
			pkg, err := l.check(path, paths, meta.Module)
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
// representation. The module's go version and each file's go:build
// version select the language rules, such as loop variable scope.
func (l *loader) check(path string, paths []string, module *struct{ Path, GoVersion string }) (*ssa.Package, error) {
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
		Types:        map[ast.Expr]types.TypeAndValue{},
		Defs:         map[*ast.Ident]types.Object{},
		Uses:         map[*ast.Ident]types.Object{},
		Selections:   map[*ast.SelectorExpr]*types.Selection{},
		Instances:    map[*ast.Ident]types.Instance{},
		FileVersions: map[*ast.File]string{},
		Scopes:       map[ast.Node]*types.Scope{},
		Implicits:    map[ast.Node]types.Object{},
	}

	if path == "" {
		// The root keeps its import path so that a package named like a
		// standard one, such as strings, does not match its intrinsics.
		path = l.root
		if l.xtest {
			path += "_test"
		}
		l.exports = gosource.Importer(l.dir, fs, files)
	}
	cfg := types.Config{Importer: l}
	if module != nil && module.GoVersion != "" {
		cfg.GoVersion = "go" + module.GoVersion
	}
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

// configName spells a package-level name the way ModelConfig expects it:
// package.Name in the scenario package root and import/path.Name in
// any other package.
func configName(root, pkg *types.Package, name string) string {
	if pkg == root {
		return pkg.Name() + "." + name
	}
	return pkg.Path() + "." + name
}

// boundary matches a method with a replacement function that takes the
// receiver first.
func boundary(root *types.Package, fn *ssa.Function) (string, *types.Signature) {
	name := fn.Name()
	sig := fn.Signature
	if r := sig.Recv(); r != nil {
		typ := types.Unalias(r.Type())
		if p, ok := typ.(*types.Pointer); ok {
			typ = types.Unalias(p.Elem())
		}
		name = typ.(*types.Named).Obj().Name() + "." + name
		args := []*types.Var{r}
		for v := range sig.Params().Variables() {
			args = append(args, v)
		}
		sig = types.NewSignatureType(nil, nil, nil, types.NewTuple(args...), sig.Results(), sig.Variadic())
	}
	return configName(root, fn.Pkg.Pkg, name), sig
}

// lockerMethod returns the function that runs when a Locker invokes Lock or
// Unlock on a *sync.Mutex or *sync.RWMutex, or nil.
func lockerMethod(fn *ssa.Function) *ssa.Function {
	r := fn.Signature.Recv()
	if r == nil || fn.Name() != "Lock" && fn.Name() != "Unlock" {
		return nil
	}
	ptr, ok := r.Type().(*types.Pointer)
	if !ok {
		return nil
	}
	var prefix string
	switch special(ptr.Elem()) {
	case "sync.Mutex":
		prefix = "mutex"
	case "sync.RWMutex":
		prefix = "rwMutex"
	default:
		return nil
	}
	if model := fn.Prog.ImportedPackage(syncModelPath); model != nil {
		return model.Func(prefix + fn.Name())
	}
	return nil
}
