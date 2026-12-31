package schedtest

import (
	"bufio"
	"bytes"
	"embed"
	"fmt"
	"go/ast"
	gobuild "go/build"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/compiler/typeinfo"
	"github.com/loov/schedtest/internal/contract"
	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/gcexportdata"
	"golang.org/x/tools/go/ssa"
)

// loader shares a file set and importer across local packages. The
// reachability walk decides which dependencies need SSA bodies.
type loader struct {
	build             gosource.Build
	overlay           map[string][]byte
	inputs            overlayInputs  // optional original root files for matching overlay positions
	literals          literalImports // optional setup discovery for a compiled test
	dir, module, root string
	xtest             bool
	prog              *ssa.Program
	exports           *gosource.Exports
	imports           map[string]*types.Package
	preload           []string
	sizes             types.Sizes // of the platform that build selects
	linkTargets       []string    // linker names of globals aliased by a loaded package
	local             map[string]*ssa.Package
	checking          map[string]bool // source packages still resolving their imports

	// contracts holds the position of a contract in each package that
	// exports listed and that has one, and checked those packages with each
	// one after its imports.
	contracts map[string]token.Position
	checked   []string
}

// loadPackage loads the selected files as a single SSA package for scenario
// analysis.
func loadPackage(meta gosource.Package, paths []string) (*ssa.Package, error) {
	return loadOverlay(meta, paths, nil)
}

func overlayPath(dir, name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(dir, name)
}

func loadOverlay(meta gosource.Package, paths []string, overlay map[string][]byte) (*ssa.Package, error) {
	return loadOverlayFiles(meta, paths, overlay, nil, nil)
}

func loadOverlayFiles(meta gosource.Package, paths []string, overlay map[string][]byte, inputs overlayInputs, literals literalImports) (*ssa.Package, error) {
	l := &loader{build: meta.Build, dir: meta.Dir, root: meta.ImportPath, prog: ssa.NewProgram(token.NewFileSet(), ssa.InstantiateGenerics|ssa.GlobalDebug), local: map[string]*ssa.Package{}, contracts: map[string]token.Position{}}
	// The caller may already have the host positions. Publish only
	// entries belonging to the file set that survives all retries.
	if inputs != nil {
		l.inputs = make(overlayInputs)
	}
	if literals != nil {
		l.literals = make(literalImports)
	}
	if len(overlay) > 0 {
		l.overlay = make(map[string][]byte, len(overlay))
		for name, src := range overlay {
			name = overlayPath(meta.Dir, name)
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
	var err error
	if l.sizes, err = l.build.Sizes(l.dir); err != nil {
		return nil, err
	}
	// Export data can introduce named types from a package before a
	// later source import. Recheck with those packages loaded first,
	// keeping the same build and export lookup.
	original := l.overlay
	var root *ssa.Package
	for {
		l.overlay = maps.Clone(original)
		n := len(l.preload)
		root, err = l.check("", paths, meta.Module)
		if n == len(l.preload) {
			break
		}
		l.prog = ssa.NewProgram(token.NewFileSet(), ssa.InstantiateGenerics|ssa.GlobalDebug)
		l.linkTargets = nil
		clear(l.local)
		clear(l.inputs)
		clear(l.literals)
	}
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
	// A linkname can point forward or across unrelated imports. Resolve
	// the other end only once every package has a declaration table.
	if len(l.linkTargets) > 0 {
		byPrefix := make(map[string]*ssa.Package)
		for _, pkg := range l.prog.AllPackages() {
			byPrefix[linkPrefix(pkg.Pkg)] = pkg
		}
		for _, target := range l.linkTargets {
			i := strings.LastIndexByte(target, '.')
			if i < 0 {
				continue
			}
			if pkg := byPrefix[target[:i]]; pkg != nil {
				markPreset(pkg, target[i+1:])
			}
		}
	}
	root.Build()
	maps.Copy(inputs, l.inputs)
	maps.Copy(literals, l.literals)
	return root, nil
}

// libModelPath names the package of Go replacements for parts of sync,
// errors, fmt, strings, runtime and other standard packages.
const libModelPath = "github.com/loov/schedtest/internal/libmodel"

//go:embed internal/libmodel/*.go
var libModelSource embed.FS

// loadSyncModel type-checks the library replacements in the scenario's type
// universe, so that their types from sync and other packages match the
// scenario's.
func (l *loader) loadSyncModel() error {
	paths, err := libModelFiles(libModelSource)
	if err != nil {
		return err
	}
	if l.overlay == nil {
		l.overlay = map[string][]byte{}
	}
	for _, name := range paths {
		data, err := libModelSource.ReadFile(name)
		if err != nil {
			return err
		}
		l.overlay[name] = data
	}
	_, err = l.check(libModelPath, paths, nil)
	return err
}

// The embed pattern includes tests and files for other platforms.
func libModelFiles(source fs.FS) ([]string, error) {
	const dir = "internal/libmodel"
	entries, err := fs.ReadDir(source, dir)
	if err != nil {
		return nil, err
	}
	ctx := gobuild.Default
	ctx.OpenFile = func(name string) (io.ReadCloser, error) { return source.Open(filepath.ToSlash(name)) }
	var paths []string
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		if match, err := ctx.MatchFile(dir, e.Name()); err != nil {
			return nil, err
		} else if match {
			paths = append(paths, dir+"/"+e.Name())
		}
	}
	return paths, nil
}

// libModel returns the function from libmodel that runs in place of a
// standard library function, or nil.
func libModel(fn *ssa.Function) *ssa.Function {
	base := fn
	if orig := fn.Origin(); orig != nil {
		base = orig
	}
	if base.Pkg == nil {
		return nil
	}
	model := fn.Prog.ImportedPackage(libModelPath)
	if model == nil {
		return nil
	}
	method := func(typ types.Type, name string) *ssa.Function {
		return fn.Prog.MethodValue(types.NewMethodSet(typ).Lookup(model.Pkg, name))
	}
	instance := func(carrier string, args []types.Type) types.Type {
		typ, err := types.Instantiate(nil, model.Pkg.Scope().Lookup(carrier).Type(), args, true)
		if err != nil {
			panic(err)
		}
		return typ
	}
	switch base.Pkg.Pkg.Path() {
	case "internal/bytealg":
		switch base.Name() {
		case "IndexByte", "IndexByteString", "LastIndexByteString", "MakeNoZero":
			return model.Func(base.Name())
		}
		return nil
	case "runtime":
		if recv := base.Signature.Recv(); recv != nil && assertionPointer(recv.Type()) {
			return model.Func("TypeAssertion" + base.Name())
		}
		if recv := base.Signature.Recv(); recv != nil && panicNilPointer(recv.Type()) {
			return model.Func("PanicNil" + base.Name())
		}
		return nil
	case "runtime/trace":
		if base.Name() == "NewTask" {
			return model.Func("NewTask")
		}
		return nil
	case "unicode/utf8":
		switch base.Name() {
		case "DecodeRune", "FullRune":
			return model.Func(base.Name())
		}
		return nil
	case "strings":
		if r := base.Signature.Recv(); r != nil {
			if ptr, ok := r.Type().(*types.Pointer); ok && types.Unalias(ptr.Elem()).(*types.Named).Obj().Name() == "Builder" {
				return method(types.NewPointer(model.Pkg.Scope().Lookup("Builder").Type()), base.Name())
			}
		}
		return nil
	case "maps":
		if base.Name() == "Clone" {
			return method(instance("Map", fn.TypeArgs()[1:]), "Clone")
		}
		return nil
	case "errors":
		if base.Name() == "AsType" {
			return method(instance("AsTypeOf", fn.TypeArgs()), "AsType")
		}
		return nil
	case "sync":
	default:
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
		return method(types.NewPointer(model.Pkg.Scope().Lookup("SyncMap").Type()), base.Name())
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
	return method(instance(carrier, fn.TypeArgs()), "Once")
}

// sourceLibrary lists standard and x/sync packages written in plain Go
// that the model runs from source. Their functions still fail
// compilation when they reach something the model lacks, such as
// reflection in sort.Slice.
var sourceLibrary = map[string]bool{
	"bufio":          true,
	"path":           true,
	"bytes":          true,
	"io":             true,
	"strings":        true,
	"cmp":            true,
	"slices":         true,
	"maps":           true,
	"sort":           true,
	"container/heap": true,
	"container/list": true,
	"container/ring": true,
	"unicode/utf8":   true,
	"unicode/utf16":  true,

	"golang.org/x/sync/errgroup":  true,
	"golang.org/x/sync/semaphore": true,
}

// Import resolves an import in the same type universe as the scenario.
func (l *loader) Import(path string) (*types.Package, error) {
	if l.checking[path] {
		return nil, fmt.Errorf("model: import cycle through %s", path)
	}
	if pkg := l.local[path]; pkg != nil {
		return pkg.Pkg, nil
	}
	// Scenario helpers run inside the model even across module boundaries.
	// Export data has no comments, so a package with contracts needs its
	// source, whatever its module.
	directive, checked := l.contracts[path]
	source := sourceLibrary[path] || path == "github.com/loov/schedtest/linear" || path == "github.com/loov/schedtest/transport"
	local := l.module != "" && (path == l.module || strings.HasPrefix(path, l.module+"/"))
	// Treat the public runners as API dependencies. Load internal/search
	// like any other local package when testing the workers themselves.
	publicRunner := path == gosource.SchedtestPath || path == gosource.NativePath || path == gosource.MachinePath
	if source || checked || local && !publicRunner {
		meta, err := l.build.Resolve(l.dir, path)
		if err != nil {
			return nil, err
		}
		if source || checked || meta.Module != nil && meta.Module.Path == l.module {
			l.sourceFirst(path)
			if len(meta.CgoFiles) > 0 || len(meta.GoFiles) == 0 {
				if checked {
					return nil, fmt.Errorf("%s: model: cannot check the contracts of %s, which uses cgo", directive, path)
				}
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
			l.imports[path] = pkg.Pkg
			return pkg.Pkg, nil
		}
	}
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	if pkg := l.imports[path]; pkg != nil && pkg.Complete() {
		return pkg, nil
	}
	// A listing that starts here can add packages with contracts, which
	// have to come before the export data that names their types.
	if err := l.exports.Find(path); err != nil {
		return nil, err
	}
	if found, err := l.findContracts(); err != nil {
		return nil, err
	} else if len(found) > 0 {
		for _, dep := range found {
			if _, err := l.Import(dep); err != nil {
				return nil, err
			}
		}
		return l.Import(path)
	}
	f, err := l.exports.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := exportReader(f)
	if err != nil {
		return nil, fmt.Errorf("reading export data for %s: %w", path, err)
	}
	return gcexportdata.Read(data, l.prog.Fset, l.imports, path)
}

// findContracts returns the packages with contracts that exports listed since
// the last call.
func (l *loader) findContracts() ([]string, error) {
	n := len(l.checked)
	for _, pkg := range l.exports.TakeDeps() {
		if pkg.Standard {
			continue
		}
		pos, err := pkg.FirstContract(l.dir)
		if err != nil {
			return nil, err
		}
		if pos.IsValid() {
			l.contracts[pkg.ImportPath] = pos
			l.checked = append(l.checked, pkg.ImportPath)
		}
	}
	return l.checked[n:], nil
}

// sourceFirst asks for another check that loads path first if export data has
// already given its types another identity.
func (l *loader) sourceFirst(path string) {
	if prior := l.imports[path]; prior != nil && prior.Scope().Len() != 0 && !slices.Contains(l.preload, path) {
		l.preload = append(l.preload, path)
	}
}

// exportReader finds the export data in a file that go list -export names.
// Before Go 1.28 that is an archive of the compiler with the data inside.
// Later versions write only the data, which gcexportdata reads directly.
func exportReader(f io.Reader) (io.Reader, error) {
	const archive = "!<arch>\n"
	r := bufio.NewReader(f)
	if start, err := r.Peek(len(archive)); err != nil && err != io.EOF {
		return nil, err
	} else if string(start) != archive {
		return r, nil
	}
	return gcexportdata.NewReader(r) //nolint:staticcheck // Nothing else extracts the data from an archive.
}

// check parses and type-checks a package before creating its SSA
// representation. The module's go version and each file's go:build
// version select the language rules, such as loop variable scope.
func (l *loader) check(path string, paths []string, module *struct{ Path, GoVersion string }) (*ssa.Package, error) {
	fs := l.prog.Fset
	var files []*ast.File
	root := path == ""
	if root {
		// The root keeps its import path so that a package named like a
		// standard one, such as strings, does not match its intrinsics.
		path = l.root
		if l.xtest {
			path += "_test"
		}
	}
	// Reading a file consumes its overlay. A recursive import must
	// fail before a second check can read the original from disk.
	if l.checking == nil {
		l.checking = make(map[string]bool)
	}
	l.checking[path] = true
	defer delete(l.checking, path)

	sources := make([][]byte, len(paths))
	directives := false
	var preset []presetVar
	for i, path := range paths {
		source, ok := l.overlay[path]
		if ok {
			delete(l.overlay, path)
		} else {
			data, err := l.build.ReadFile(path)
			if err != nil {
				return nil, err
			}
			source = data
		}
		sources[i] = source
		mode := parser.SkipObjectResolution
		if bytes.Contains(source, []byte("schedtest:")) || bytes.Contains(source, []byte("//go:embed")) || bytes.Contains(source, []byte("//go:linkname")) {
			mode |= parser.ParseComments
		}
		file, err := parser.ParseFile(fs, path, source, mode)
		if err != nil {
			return nil, err
		}
		if err := gosource.CheckDirectives(fs, file); err != nil {
			return nil, err
		}
		if root && l.inputs != nil {
			l.inputs[fs.File(file.Pos())] = overlayInput{source, file}
		}
		directives = directives || contract.Present(file)
		preset = append(preset, presetVars(file)...)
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

	if root {
		if l.exports == nil {
			l.exports = l.build.Exports(l.dir, files)
			if _, err := l.findContracts(); err != nil {
				return nil, err
			}
		}
		l.imports = make(map[string]*types.Package)
		// libmodel always imports strings (and hence io) and slices.
		// Load them, and the packages with contracts, before export data
		// can give them different types.
		for _, dep := range slices.Concat([]string{"strings", "slices"}, l.preload, l.checked) {
			if _, err := l.Import(dep); err != nil {
				return nil, err
			}
		}
	}
	cfg := types.Config{Importer: l, Sizes: l.sizes}
	if module != nil && module.GoVersion != "" {
		cfg.GoVersion = "go" + module.GoVersion
	}
	if directives {
		// Contracts are comments in the checked source, so the package
		// type-checks without them. That check gives the rewrite the
		// types of lock state receivers.
		pre := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Scopes: map[ast.Node]*types.Scope{}, Selections: map[*ast.SelectorExpr]*types.Selection{}, Instances: map[*ast.Ident]types.Instance{}}
		prePkg, err := cfg.Check(path, fs, files, pre)
		if err != nil {
			return nil, err
		}
		c := contract.New(fs, prePkg, pre, files)
		for i, file := range files {
			if !contract.Present(file) {
				continue
			}
			source, err := c.Rewrite(file, sources[i])
			if err != nil {
				return nil, err
			}
			if files[i], err = parser.ParseFile(fs, paths[i], source, parser.SkipObjectResolution); err != nil {
				return nil, err
			}
			// SSA positions now refer to the reparsed file. Preserve the
			// bytes its offsets address for source variant matching.
			if root && l.inputs != nil {
				delete(l.inputs, fs.File(file.Pos()))
				l.inputs[fs.File(files[i].Pos())] = overlayInput{source, files[i]}
			}
			// Rewrite inserts statements in the original declarations
			// and appends every generated function after them.
			for _, decl := range files[i].Decls[len(file.Decls):] {
				if fn, ok := decl.(*ast.FuncDecl); ok {
					fn.Doc = generatedContract
				}
			}
		}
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
	if l.literals != nil && !root && module != nil && module.Path == l.module {
		l.literals.record(pkg, info)
	}
	prepareConversions(info, files)
	prepareRanges(info)
	prepareMapAppends(info, files)
	created := l.prog.CreatePackage(pkg, files, info, true)
	typeinfo.NumberLocals(created, files)
	for _, v := range preset {
		if markPreset(created, v.name) && v.target != "" {
			l.linkTargets = append(l.linkTargets, v.target)
		}
	}
	return created, nil
}

func prepareRanges(info *types.Info) {
	for node := range info.Scopes {
		loop, ok := node.(*ast.RangeStmt)
		if !ok {
			continue
		}
		// go/ssa only recognizes a bare _ as a blank iteration variable.
		loop.Key = ast.Unparen(loop.Key)
		loop.Value = ast.Unparen(loop.Value)
		if loop.Value != nil {
			id, ok := loop.Value.(*ast.Ident)
			if !ok || id.Name != "_" {
				continue
			}
		}
		// go/ssa evaluates every range operand. Like the Go compiler, give
		// it the constant length when the loop needs only array indices.
		x := ast.Unparen(loop.X)
		t := info.TypeOf(x).Underlying()
		if p, ok := t.(*types.Pointer); ok {
			t = p.Elem().Underlying()
		}
		if a, ok := t.(*types.Array); ok && constantArrayLen(info, x) {
			info.Types[x] = types.TypeAndValue{Type: types.Typ[types.Int], Value: constant.MakeInt64(a.Len())}
		}
	}
}

// A receive or nonconstant call makes len(x) nonconstant. Conversions
// look like calls in the syntax tree, and function bodies run later.
func constantArrayLen(info *types.Info, x ast.Expr) bool {
	constantLen := true
	ast.Inspect(x, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.UnaryExpr:
			if e.Op == token.ARROW {
				constantLen = false
			}
		case *ast.CallExpr:
			if info.Types[e].Value != nil {
				return false
			}
			if !info.Types[e.Fun].IsType() {
				constantLen = false
			}
		}
		return constantLen
	})
	return constantLen
}

// generatedContract marks exactly the function declarations the rewrite
// appended. SSA keeps their syntax, so the marker follows the declaration
// without reserving any function or method names in ordinary packages.
var generatedContract = &ast.CommentGroup{List: []*ast.Comment{{Text: "// generated by schedtest"}}}

func contractFunc(fn *ssa.Function) bool {
	if fn == nil {
		return false
	}
	decl, ok := fn.Syntax().(*ast.FuncDecl)
	return ok && decl.Doc == generatedContract
}

// presetMember prefixes a second entry in Package.Members for a variable
// that presetVars found. No identifier has a colon.
const presetMember = "go:"

func markPreset(pkg *ssa.Package, name string) bool {
	g := pkg.Var(name)
	if g == nil {
		return false
	}
	pkg.Members[presetMember+name] = g
	return true
}

type presetVar struct{ name, target string }

// presetVars names the variables that a go:embed or go:linkname directive in
// file gives a value from outside the Go source.
func presetVars(file *ast.File) []presetVar {
	var names []presetVar
	for _, group := range file.Comments {
		for _, c := range group.List {
			words := strings.Fields(c.Text)
			switch {
			case words[0] == "//go:linkname" && len(words) == 3:
				names = append(names, presetVar{name: words[1], target: words[2]})
			case words[0] == "//go:embed":
				// The directive applies to the next variable, which other
				// comments and blank lines can separate from it.
				if name := varAfter(file, c.End()); name != "" {
					names = append(names, presetVar{name: name})
				}
			}
		}
	}
	return names
}

// varAfter names the first package variable declared after pos.
func varAfter(file *ast.File, pos token.Pos) string {
	for _, decl := range file.Decls {
		d, ok := decl.(*ast.GenDecl)
		if !ok || d.Tok != token.VAR {
			continue
		}
		for _, spec := range d.Specs {
			if spec.Pos() > pos {
				return spec.(*ast.ValueSpec).Names[0].Name
			}
		}
	}
	return ""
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

// libraryStep reports whether fn is libmodel code whose loads and stores
// belong to the step around them. Such code stands for one library operation,
// and what it reads and writes is the model's own bookkeeping, which no Go
// program can see half done. The functions of the program that it calls are
// not part of it and keep their scheduling points. A strings.Builder is not
// safe for concurrent use, so two actors that share one do race on its
// fields.
func libraryStep(fn *ssa.Function) bool {
	for fn.Parent() != nil {
		fn = fn.Parent()
	}
	if orig := fn.Origin(); orig != nil {
		fn = orig
	}
	if fn.Pkg == nil || fn.Pkg.Pkg.Path() != libModelPath {
		return false
	}
	r := fn.Signature.Recv()
	return r == nil || !types.Identical(r.Type(), types.NewPointer(fn.Pkg.Type("Builder").Type()))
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
	if model := fn.Prog.ImportedPackage(libModelPath); model != nil {
		return model.Func(prefix + fn.Name())
	}
	return nil
}
