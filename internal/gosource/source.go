// Package gosource selects files and dependencies for the Go source tools.
package gosource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"go/version"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/proctree"
)

// Build describes the go command whose view of the source a tool needs.
// The zero Build follows the environment and, unless Installed is set, the
// flags this binary was built with.
type Build struct {
	Context   context.Context // stops the go command, or nil
	CacheDir  string          // override GOCACHE for an isolated build
	Flags     []string        // go build flags, such as -tags=integration
	Fuzz      bool            // instrument the test binary for coverage-guided fuzzing
	CoverMode string          // testing.CoverMode of the package test host
}

// Installed marks a command that was built on its own, such as schedtest. It
// must not impose the settings it was built with on the user's package. Any
// other binary contains the scenarios it compiles, so the model has to
// select the files that were built into it. A command sets this in main.
var Installed bool

// pathFlags names the build flags whose value is a file or directory.
var pathFlags = []string{"overlay", "modfile", "pkgdir"}

// flags returns the build flags for go list. go list runs in other
// directories than this process, so the files that flags name become
// absolute, also those in GOFLAGS.
func (b Build) flags(env []string) []string {
	var flags []string
	if !Installed {
		flags = flagsFrom(settings(), env)
	}
	for _, flag := range env {
		if name, _, _ := strings.Cut(strings.TrimLeft(flag, "-"), "="); slices.Contains(pathFlags, name) {
			flags = append(flags, absolute(flag))
		}
	}
	if !Installed {
		flags = append(flags, command.Current.Flags...)
		if path := command.Current.Overlay; path != "" {
			flags = append(flags, "-overlay="+path)
		}
	}
	for _, flag := range b.Flags {
		flags = append(flags, absolute(flag))
	}
	return flags
}

// absolute makes the path in a flag absolute.
func absolute(flag string) string {
	name, value, _ := strings.Cut(strings.TrimLeft(flag, "-"), "=")
	if slices.Contains(pathFlags, name) && value != "" {
		if path, err := filepath.Abs(value); err == nil {
			return "-" + name + "=" + path
		}
	}
	return flag
}

// overlays caches the Replace map of each overlay file. Like listed, it
// assumes the files do not change while the process runs.
var overlays sync.Map // path → func() (map[string]string, error)

// replacements returns the Replace map of the overlay file at path.
func replacements(path string) (map[string]string, error) {
	if load, ok := overlays.Load(path); ok {
		return load.(func() (map[string]string, error))()
	}
	load, _ := overlays.LoadOrStore(path, sync.OnceValues(func() (map[string]string, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var overlay struct{ Replace map[string]string }
		if err := json.Unmarshal(data, &overlay); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		replace := make(map[string]string, len(overlay.Replace))
		for from, to := range overlay.Replace {
			// Go resolves a relative entry in the directory it was started
			// in. go list runs in others, and a test binary sees only the
			// one of its package, so nothing here can know that directory.
			if !filepath.IsAbs(from) || to != "" && !filepath.IsAbs(to) {
				return nil, fmt.Errorf("%s: overlay replacement %q -> %q must use absolute paths, because a test binary does not know where go was started", path, from, to)
			}
			from = filepath.Clean(from)
			if _, duplicate := replace[from]; duplicate {
				return nil, fmt.Errorf("%s: duplicate overlay path %q", path, from)
			}
			if to != "" { // empty marks a deletion
				to = filepath.Clean(to)
			}
			replace[from] = to
		}
		return replace, nil
	}))
	return load.(func() (map[string]string, error))()
}

// flagValue returns the last value of a flag in a list of joined flags.
func flagValue(flags []string, name string) (string, bool) {
	for _, flag := range slices.Backward(flags) {
		key, value, joined := strings.Cut(strings.TrimLeft(flag, "-"), "=")
		if key == name {
			if !joined {
				value = "true"
			}
			return value, true
		}
	}
	return "", false
}

// overlay looks for the last overlay flag in the same order as flags.
// The binary build settings never contain an overlay.
func (b Build) overlay(env []string) (map[string]string, error) {
	path, ok := flagValue(b.Flags, "overlay")
	if !ok && !Installed {
		if command.Current.Overlay != "" {
			path, ok = command.Current.Overlay, true
		} else {
			path, ok = flagValue(command.Current.Flags, "overlay")
		}
	}
	if !ok {
		path, _ = flagValue(env, "overlay")
	}
	if path == "" {
		return nil, nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return replacements(abs)
}

// OverlayFiles returns the active replacements for this build. The map
// is shared and callers must not change it. An empty path deletes a file.
func (b Build) OverlayFiles() (map[string]string, error) {
	env, err := b.GOFLAGS()
	if err != nil {
		return nil, err
	}
	return b.overlay(env)
}

// ReadFile reads a source file as the go command sees it, through the
// -overlay flag, which can come from GOFLAGS.
func (b Build) ReadFile(name string) ([]byte, error) {
	replace, err := b.OverlayFiles()
	if err != nil {
		return nil, err
	}
	// Go keys overlays by path. A symlink to a package directory
	// can name a different package with its own replacements.
	if len(replace) > 0 {
		abs, err := filepath.Abs(name)
		if err != nil {
			return nil, err
		}
		if to, ok := replace[abs]; ok {
			return os.ReadFile(to)
		}
	}
	return os.ReadFile(name)
}

// Package contains the files selected by the Go tool for this build.
type Package struct {
	Build                                        Build `json:"-"` // what selected the files
	Dir, ImportPath, Name                        string
	Module                                       *struct{ Path, GoVersion string }
	Standard                                     bool // from the standard library
	GoFiles, TestGoFiles, XTestGoFiles, CgoFiles []string
	IgnoredGoFiles                               []string // left out by build constraints
	Error                                        *struct{ Err string }
	DepsErrors                                   []*struct{ Err string }
}

// List returns the Go package selected by the build settings in dir.
func List(dir string) (Package, error) { return Build{}.List(dir) }

// List returns the Go package in dir.
func (b Build) List(dir string) (Package, error) { return b.Resolve(dir, ".") }

// packageFields are the go list fields that fill a Package.
const packageFields = "Dir,ImportPath,Name,Module,Standard,GoFiles,TestGoFiles,XTestGoFiles,CgoFiles,Error,DepsErrors"

// listed holds the packages that an Importer's go list call already
// described, keyed by build, directory and import path, so Resolve need
// not start go again for each of them. Like the loaders that use it, it
// assumes the files do not change while the process runs.
var listed sync.Map // listKey → Package

type listKey struct {
	dir, path, flags, environment string
	installed                     bool
}

func (b Build) listKey(dir, path string) (listKey, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return listKey{}, err
	}
	// go list also applies the flags that flags() leaves in GOFLAGS.
	env, err := b.GOFLAGS()
	if err != nil {
		return listKey{}, err
	}
	// The same directory can belong to several workspaces with
	// different replacements. Keep the environment selecting modules,
	// go env defaults and target files with the listing.
	values := flagEnv()
	keys := make([]string, len(values), len(values)+len(listSettings))
	copy(keys, values[:])
	for _, name := range listSettings {
		keys = append(keys, os.Getenv(name))
	}
	return listKey{dir, path, strings.Join(b.flags(env), "\x00"), strings.Join(keys, "\x00"), Installed}, nil
}

// TestKey identifies a build within a process. Like package listings,
// it assumes unchanged files and go env defaults for that lifetime.
type TestKey struct {
	listKey
	fuzz      bool
	coverMode string
}

// TestKey includes the settings used for package selection and any
// additional instrumentation requested by the test driver.
func (b Build) TestKey(dir string) (TestKey, error) {
	k, err := b.listKey(dir, ".")
	return TestKey{k, b.Fuzz, b.CoverMode}, err
}

// Match lists the packages that a pattern names in the working directory.
// It leaves errors in a package for go test to report.
func (b Build) Match(pattern string) ([]Package, error) {
	data, err := b.goList("", "-e", "-json=Dir,ImportPath,Name,Module,GoFiles,TestGoFiles,XTestGoFiles,CgoFiles,IgnoredGoFiles", pattern)
	if err != nil {
		return nil, fmt.Errorf("listing %s: %w", pattern, err)
	}
	pkgs, err := readList[Package](data)
	for i := range pkgs {
		pkgs[i].Build = b
	}
	return pkgs, err
}

// readList stages the package stream until a clean EOF. A malformed
// suffix must not leave the prefix in either export or package caches.
func readList[T any](data []byte) ([]T, error) {
	var records []T
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var record T
		if err := dec.Decode(&record); err != nil {
			if errors.Is(err, io.EOF) {
				return records, nil
			}
			return nil, fmt.Errorf("decoding go list output: %w", err)
		}
		records = append(records, record)
	}
}

// Resolve asks Go which files belong to path in the current build.
func Resolve(dir, path string) (Package, error) { return Build{}.Resolve(dir, path) }

// Resolve asks Go which files belong to path, as imported from dir.
func (b Build) Resolve(dir, path string) (Package, error) {
	var pkg Package
	key, err := b.listKey(dir, path)
	if err != nil {
		return pkg, err
	}
	if cached, ok := listed.Load(key); ok {
		pkg = cached.(Package)
	} else {
		fields := packageFields
		if path == "." {
			fields += ",IgnoredGoFiles" // List needs these for AddedTestFiles.
		}
		data, err := b.goList(dir, "-e", "-json="+fields, path)
		if err != nil {
			return pkg, fmt.Errorf("loading %s from %s: %w", path, dir, err)
		}
		if err := json.Unmarshal(data, &pkg); err != nil {
			return pkg, fmt.Errorf("loading %s from %s: %w", path, dir, err)
		}
	}
	pkg.Build = b
	if pkg.Error != nil {
		return pkg, fmt.Errorf("loading %s from %s: %s", path, dir, pkg.Error.Err)
	}
	if len(pkg.DepsErrors) > 0 {
		return pkg, fmt.Errorf("loading %s from %s: %s", path, dir, pkg.DepsErrors[0].Err)
	}
	return pkg, nil
}

// AddedTestFiles parses files added by TestBinary's private build tag
// to a package returned by List. Most packages have no excluded files.
func (pkg Package) AddedTestFiles(tag string) ([]*ast.File, error) {
	if len(pkg.IgnoredGoFiles) == 0 {
		return nil, nil
	}
	b := pkg.Build
	env, err := b.GOFLAGS()
	if err != nil {
		return nil, err
	}
	tags, _ := flagValue(b.TestFlags(env, tag), "tags")
	b.Flags = append(slices.Clone(b.Flags), "-tags="+tags)
	child, err := b.List(pkg.Dir)
	if err != nil {
		return nil, err
	}
	fs := token.NewFileSet()
	var files []*ast.File
	for _, base := range slices.Concat(child.GoFiles, child.CgoFiles, child.TestGoFiles, child.XTestGoFiles) {
		if !slices.Contains(pkg.IgnoredGoFiles, base) {
			continue
		}
		path := filepath.Join(pkg.Dir, base)
		src, err := b.ReadFile(path)
		if err != nil {
			return nil, err
		}
		file, err := parser.ParseFile(fs, path, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}

// TestFiles selects the package containing source, including external
// tests only when source itself belongs to that package.
func (pkg Package) TestFiles(source string) ([]string, error) {
	return pkg.Files(source, true)
}

// Files selects the files built with source. Only a test binary
// includes test files and the initializers they declare.
func (pkg Package) Files(source string, tests bool) ([]string, error) {
	files := pkg.GoFiles
	if tests && slices.Contains(pkg.XTestGoFiles, source) {
		files = pkg.XTestGoFiles
	} else {
		if len(pkg.CgoFiles) > 0 {
			return nil, fmt.Errorf("cgo unsupported")
		}
		if tests {
			files = slices.Concat(files, pkg.TestGoFiles)
		}
	}
	if !slices.Contains(files, source) {
		return nil, fmt.Errorf("%s is not active in %s", source, pkg.Dir)
	}
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = filepath.Join(pkg.Dir, f)
	}
	return paths, nil
}

// Importer resolves dependencies with the zero Build.
func Importer(dir string, fs *token.FileSet, files []*ast.File) types.Importer {
	return Build{}.Importer(dir, fs, files)
}

// Importer resolves the module's actual dependencies, including local
// replace directives. Keep it scoped to one type-checking session.
func (b Build) Importer(dir string, fs *token.FileSet, files []*ast.File) types.Importer {
	return importer.ForCompiler(fs, "gc", b.ExportLookup(dir, files))
}

// ExportLookup opens compiler export data for the same build as Importer.
func (b Build) ExportLookup(dir string, files []*ast.File) importer.Lookup {
	return b.Exports(dir, files).Open
}

// Exports finds the compiler export data of the packages that a type check
// imports. It is not safe for concurrent use.
type Exports struct {
	build Build
	dir   string
	files map[string]string // export data by import path
	batch error             // from listing the direct imports
	deps  []Package
}

// Exports lists what files import, as seen from dir.
func (b Build) Exports(dir string, files []*ast.File) *Exports {
	// Ask Go for every direct import in one invocation. A generated
	// file can introduce an extra import during a later type check.
	e := &Exports{build: b, dir: dir, files: map[string]string{}}
	var args []string
	for _, file := range files {
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil || path == "" || strings.HasPrefix(path, "-") {
				continue
			}
			if !slices.Contains(args, path) {
				args = append(args, path)
			}
		}
	}
	if len(args) > 0 {
		_, e.batch = e.list(append([]string{"-e"}, args...)...)
	}
	return e
}

// list records the packages that args name and everything they import. It
// returns the import path of the last one that args name.
func (e *Exports) list(args ...string) (last string, err error) {
	data, err := e.build.goList(e.dir, append([]string{"-deps", "-export", "-json=Export," + packageFields}, args...)...)
	if err != nil {
		return "", err
	}
	rows, err := readList[struct {
		Package
		Export string
	}](data)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", errors.New("empty go list output")
	}
	key, keyErr := e.build.listKey(e.dir, "")
	for _, row := range rows {
		pkg := row.Package
		last = pkg.ImportPath
		if _, ok := e.files[last]; !ok {
			pkg.Build = e.build
			e.deps = append(e.deps, pkg)
		}
		e.files[last] = row.Export
		if keyErr == nil {
			key.path = last
			listed.Store(key, row.Package)
		}
	}
	return last, nil
}

// Find lists path unless an earlier listing has its export data.
func (e *Exports) Find(path string) error {
	if path == "" || strings.HasPrefix(path, "-") {
		return fmt.Errorf("unsupported import %q", path)
	}
	if e.files[path] != "" {
		return nil
	}
	last, err := e.list(path)
	if err == nil && e.files[last] == "" {
		err = errors.New("no export data")
	}
	if err != nil {
		return fmt.Errorf("loading %s: %w", path, errors.Join(err, e.batch))
	}
	e.files[path] = e.files[last] // vendoring can give it another path
	return nil
}

// Open opens the export data of path.
func (e *Exports) Open(path string) (io.ReadCloser, error) {
	if err := e.Find(path); err != nil {
		return nil, err
	}
	return os.Open(e.files[path])
}

// TakeDeps returns the packages listed since its last call, each one after
// the packages it imports.
func (e *Exports) TakeDeps() []Package {
	deps := e.deps
	e.deps = nil
	return deps
}

// contracts caches FirstContract. Like listed, it assumes the files do not
// change while the process runs.
var contracts sync.Map // listKey → firstContract

type firstContract struct {
	pos token.Position
	err error
}

// FirstContract returns the position of a contract directive in the Go files
// of the package without its tests. The position is not valid if there is
// none. A directive that no tool would read is an error, since the check it
// asks for would be missing. dir is where the listing of the package ran.
func (pkg Package) FirstContract(dir string) (token.Position, error) {
	key, err := pkg.Build.listKey(dir, pkg.ImportPath)
	if err != nil {
		return token.Position{}, err
	}
	if found, ok := contracts.Load(key); ok {
		found := found.(firstContract)
		return found.pos, found.err
	}
	pos, err := pkg.firstContract()
	if ctx := pkg.Build.Context; ctx == nil || ctx.Err() == nil {
		contracts.Store(key, firstContract{pos, err})
	}
	return pos, err
}

func (pkg Package) firstContract() (first token.Position, err error) {
	for _, base := range slices.Concat(pkg.GoFiles, pkg.CgoFiles) {
		name := filepath.Join(pkg.Dir, base)
		data, err := pkg.Build.ReadFile(name)
		if err != nil {
			return first, err
		}
		if !bytes.Contains(data, []byte("schedtest:")) {
			continue
		}
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, name, data, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return first, err
		}
		if err := CheckDirectives(fs, file); err != nil {
			return first, err
		}
		for _, group := range file.Comments {
			for _, c := range group.List {
				if name, _, _ := Directive(c.Text); IsContract(name) && !first.IsValid() {
					first = fs.Position(c.Pos())
				}
			}
		}
	}
	return first, nil
}

// Sizes returns the type sizes of the platform that go list compiles the
// export data for: the one of this binary, or for an Installed command the
// one that the go command selects, which can come from go env -w.
func (b Build) Sizes(dir string) (types.Sizes, error) {
	compiler, arch := runtime.Compiler, runtime.GOARCH
	if Installed {
		data, err := b.goList(dir, "-e", "-json=false", "-f", "{{context.Compiler}} {{context.GOARCH}}", "unsafe")
		if err != nil {
			return nil, fmt.Errorf("asking go for the target: %w", err)
		}
		compiler, arch, _ = strings.Cut(strings.TrimSpace(string(data)), " ")
	}
	if compiler != "gc" {
		// The importer reads only the export data of gc.
		return nil, fmt.Errorf("compiler %s is not supported, only gc", compiler)
	}
	if sizes := types.SizesFor(compiler, arch); sizes != nil {
		return sizes, nil
	}
	return nil, fmt.Errorf("unknown GOARCH %s", arch)
}

// goList runs go list with the context and flags of b. TestInputs runs
// its own listings with different flags for each graph.
func (b Build) goList(dir string, args ...string) ([]byte, error) {
	env, err := b.GOFLAGS()
	if err != nil {
		return nil, err
	}
	if _, err := b.overlay(env); err != nil {
		return nil, err
	}
	return b.goCommand(dir, slices.Concat([]string{"list"}, b.flags(env), args)...)
}

// toolchainName drops the experiment suffix from runtime.Version.
// envFrom passes the experiments to the toolchain separately.
func toolchainName(v string) string {
	name, _, _ := strings.Cut(v, " ")
	name, _, _ = strings.Cut(name, "-X:")
	return name
}

// goCommand returns the output of a go command, or an error with what it
// wrote to standard error. It stops with the context of b.
func (b Build) goCommand(dir string, args ...string) ([]byte, error) {
	ctx := b.Context
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.WaitDelay = time.Second // for compilers that keep the output open
	cmd.Dir = dir
	// Environ sets PWD to dir. Without it go list resolves symlinks in the
	// directory and reports other paths than the compiler recorded.
	cmd.Env = cmd.Environ()
	if !Installed {
		// Release tags and export data depend on the Go version. The
		// launcher on PATH may select a different one for this module.
		toolchain := toolchainName(runtime.Version())
		if version.IsValid(toolchain) {
			cmd.Env = append(cmd.Env, "GOTOOLCHAIN="+toolchain)
		}
		cmd.Env = append(cmd.Env, envFrom(settings())...)
	}
	if b.CacheDir != "" {
		cmd.Env = append(cmd.Env, "GOCACHE="+b.CacheDir)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	var err error
	if ctx.Done() == nil {
		err = cmd.Run()
	} else {
		err = proctree.Run(cmd)
	}
	data := stdout.Bytes()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
		return data, err
	}
	return data, nil
}

// goflags caches the result of GOFLAGS by the environment that selects it.
// Like listed, it assumes that no go env -w runs while the process does.
var goflags sync.Map // flagEnvironment → []string

// flagEnvironment includes the inputs to os.UserConfigDir. Storing
// them directly avoids building the default GOENV path per source file.
type flagEnvironment [7]string

func flagEnv() flagEnvironment {
	return flagEnvironment{
		os.Getenv("GOFLAGS"), os.Getenv("GOENV"), os.Getenv("GOROOT"),
		os.Getenv("HOME"), os.Getenv("XDG_CONFIG_HOME"), os.Getenv("AppData"), os.Getenv("home"),
	}
}

// GOFLAGS returns the flags that the go command takes from the environment
// or from go env -w. go list and go test apply them on their own, so only
// a caller that acts on one of them needs this.
func (b Build) GOFLAGS() ([]string, error) {
	key := flagEnv()
	if flags, ok := goflags.Load(key); ok {
		return flags.([]string), nil
	}
	// The value does not depend on the directory, and a test can have
	// removed the current one.
	data, err := b.goCommand(os.TempDir(), "env", "-json=false", "GOFLAGS")
	if err != nil {
		return nil, fmt.Errorf("go env GOFLAGS: %w", err)
	}
	flags, err := splitQuoted(string(data))
	if err != nil {
		return nil, fmt.Errorf("parsing GOFLAGS: %w", err)
	}
	goflags.Store(key, flags)
	return flags, nil
}

// splitQuoted splits a list of flags like the go command does. Quotes can
// surround a whole field, and nothing inside them is an escape.
func splitQuoted(s string) ([]string, error) {
	const space = " \t\r\n"
	var fields []string
	for s = strings.TrimLeft(s, space); s != ""; s = strings.TrimLeft(s, space) {
		var field string
		if quote := s[:1]; quote == "'" || quote == `"` {
			var closed bool
			if field, s, closed = strings.Cut(s[1:], quote); !closed {
				return nil, fmt.Errorf("unterminated %s string", quote)
			}
		} else if i := strings.IndexAny(s, space); i >= 0 {
			field, s = s[:i], s[i:]
		} else {
			field, s = s, ""
		}
		fields = append(fields, field)
	}
	return fields, nil
}

var settings = sync.OnceValue(func() []debug.BuildSetting {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return nil
	}
	return info.Settings
})

// TrimmedPaths reports whether the running binary uses import paths
// for source positions.
func TrimmedPaths() bool {
	for _, s := range settings() {
		if s.Key == "-trimpath" {
			return s.Value == "true"
		}
	}
	return false
}

// Instrumented reports whether the compiler added race or sanitizer checks.
func Instrumented() bool {
	for _, s := range settings() {
		if s.Value == "true" && (s.Key == "-race" || s.Key == "-msan" || s.Key == "-asan") {
			return true
		}
	}
	return false
}

// flagsFrom selects the go build flags that change which files and
// export data belong to a package.
func flagsFrom(settings []debug.BuildSetting, env []string) []string {
	var flags []string
	for _, s := range settings {
		switch s.Key {
		case "-tags":
			flags = append(flags, "-tags="+s.Value)
		case "-mod":
			flags = append(flags, "-mod="+s.Value)
		case "-race", "-msan", "-asan":
			if s.Value == "true" {
				flags = append(flags, s.Key)
			}
		}
	}
	// Go omits disabled settings from the binary. Override any
	// corresponding defaults that go list would inherit from GOFLAGS.
	if len(settings) > 0 && len(env) > 0 {
		for _, name := range []string{"tags", "race", "msan", "asan"} {
			if _, set := flagValue(flags, name); set {
				continue
			}
			value, _ := flagValue(env, name)
			if name == "tags" {
				if value != "" {
					flags = append(flags, "-tags=")
				}
			} else if enabled, _ := strconv.ParseBool(value); enabled {
				flags = append(flags, "-"+name+"=false")
			}
		}
	}
	return flags
}

// targetSettings change the files selected for a target platform.
var targetSettings = []string{
	"CGO_ENABLED", "GOEXPERIMENT", "GOOS", "GOARCH",
	"GO386", "GOAMD64", "GOARM", "GOARM64", "GOMIPS", "GOMIPS64", "GOPPC64", "GORISCV64", "GOWASM",
}

var listSettings = append([]string{"GOWORK", "GO111MODULE", "GOMODCACHE", "GOPATH", "GOTOOLCHAIN"}, targetSettings...)

// envFrom selects the environment that changes file selection. The target
// comes from the binary, because the environment can name another one than
// a cross-compiled binary runs on.
func envFrom(settings []debug.BuildSetting) []string {
	// An empty variable still inherits go env -w. A comma is an
	// empty experiment list and overrides that default too.
	experiments := ","
	var env []string
	for _, s := range settings {
		if s.Key == "GOEXPERIMENT" {
			experiments = s.Value
			continue
		}
		if slices.Contains(targetSettings, s.Key) {
			env = append(env, s.Key+"="+s.Value)
		}
	}
	return append(env, "GOEXPERIMENT="+experiments)
}

// CancelConstructor reports whether fn returns a fresh context cancellation
// function. A callback from any other package call may come from the caller.
func CancelConstructor(fn *types.Func) bool {
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != "context" {
		return false
	}
	for _, name := range []string{"WithCancel", "WithCancelCause", "WithDeadline", "WithDeadlineCause", "WithTimeout", "WithTimeoutCause"} {
		if fn.Pkg().Scope().Lookup(name) == fn {
			return true
		}
	}
	return false
}

// TestBinary builds the same package that List and ReadFile selected,
// adding a private build tag and generated test files. The temporary
// overlay must preserve any replacements used during analysis.
func (b Build) TestBinary(dir, out, overlay, tag string, files map[string]string) error {
	env, err := b.GOFLAGS()
	if err != nil {
		return err
	}
	base, err := b.overlay(env)
	if err != nil {
		return err
	}
	replace := make(map[string]string)
	for name, path := range base {
		replace[name] = path
	}
	for name, path := range files {
		if _, exists := replace[name]; exists {
			return fmt.Errorf("test overlay already replaces %s", name)
		}
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			return fmt.Errorf("refusing to shadow %s", name)
		}
		replace[name] = path
	}
	data, err := json.Marshal(struct{ Replace map[string]string }{replace})
	if err != nil {
		return err
	}
	if err := os.WriteFile(overlay, data, 0600); err != nil {
		return err
	}
	args := append([]string{"test", "-c"}, b.TestFlags(env, tag)...)
	if b.CoverMode != "" {
		// The host delegates its coverage directory and profile to this
		// binary. Instrument only go test, not the go list for its inputs.
		args = append(args, "-cover", "-covermode="+b.CoverMode)
	}
	if b.Fuzz {
		// Only the presence of -fuzz affects instrumentation. The test
		// driver receives the original selector when the binary runs.
		args = append(args, "-fuzz=.")
	}
	args = append(args, "-overlay="+overlay, "-o", out, ".")
	_, err = b.goCommand(dir, args...)
	return err
}

// TestHost reconstructs the source selection that TestBinary used for
// analysis. The running child's build info records its effective tags as
// a comma-separated list, even for the older space-separated syntax.
func TestHost(tag string) Build {
	for _, setting := range settings() {
		if setting.Key == "-tags" {
			tags := strings.Split(setting.Value, ",")
			original := slices.DeleteFunc(tags, func(t string) bool { return t == tag })
			// Even an empty list must override GOFLAGS in a go list child.
			return Build{Flags: []string{"-tags=" + strings.Join(original, ",")}}
		}
	}
	return Build{}
}

// TestFlags returns the flags for a test binary given GOFLAGS and an
// optional additional build tag.
func (b Build) TestFlags(env []string, tag string) []string {
	flags := b.flags(env)
	for _, s := range settings() {
		if !Installed && s.Key == "-ldflags" {
			flags = append(flags, "-ldflags="+s.Value)
		}
	}
	if TrimmedPaths() {
		flags = append(flags, "-trimpath")
	}
	if tag != "" {
		if tags, ok := flagValue(flags, "tags"); ok && tags != "" {
			// Keep the syntax selected by the go command. Mixing legacy
			// space-separated or quoted tags with commas changes the set.
			if strings.ContainsAny(tags, " '") {
				tag = tags + " " + tag
			} else {
				tag = tags + "," + tag
			}
		}
		flags = append(flags, "-tags="+tag)
	}
	return flags
}
