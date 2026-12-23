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
	"go/token"
	"go/types"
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
	Context context.Context // stops go list, or nil
	Flags   []string        // go build flags, such as -tags=integration
}

// Installed marks a command that was built on its own, such as schedgen. It
// must not impose the settings it was built with on the user's package. Any
// other binary contains the scenarios it compiles, so the interpreter has to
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
		flags = flagsFrom(settings())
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
			if !filepath.IsAbs(from) || to != "" && !filepath.IsAbs(to) {
				return nil, fmt.Errorf("%s: overlay replacement %q -> %q must use absolute paths", path, from, to)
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

// overlay looks for the last overlay flag in the same order as flags.
// The binary build settings never contain an overlay.
func (b Build) overlay(env []string) (map[string]string, error) {
	find := func(flags []string) (string, bool) {
		for _, flag := range slices.Backward(flags) {
			if path, ok := strings.CutPrefix(strings.TrimLeft(flag, "-"), "overlay="); ok {
				return path, true
			}
		}
		return "", false
	}
	path, ok := find(b.Flags)
	if !ok && !Installed {
		if command.Current.Overlay != "" {
			path, ok = command.Current.Overlay, true
		} else {
			path, ok = find(command.Current.Flags)
		}
	}
	if !ok {
		path, _ = find(env)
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

// CheckOverlay verifies the replacement paths before starting go test.
func (b Build) CheckOverlay() error {
	env, err := b.GOFLAGS()
	if err != nil {
		return err
	}
	_, err = b.overlay(env)
	return err
}

// ReadFile reads a source file as the go command sees it, through the
// -overlay flag, which can come from GOFLAGS.
func (b Build) ReadFile(name string) ([]byte, error) {
	env, err := b.GOFLAGS()
	if err != nil {
		return nil, err
	}
	replace, err := b.overlay(env)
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
	Dir, ImportPath                              string
	Module                                       *struct{ Path, GoVersion string }
	GoFiles, TestGoFiles, XTestGoFiles, CgoFiles []string
	IgnoredGoFiles                               []string // left out by build constraints
	Error                                        *struct{ Err string }
	DepsErrors                                   []*struct{ Err string }
}

// List returns the Go package selected by the build settings in dir.
func List(dir string) (Package, error) { return Build{}.List(dir) }

type listCacheKey struct{}

// WithListCache shares package listings in this context while an overlay
// stays fixed. The next overlay can add or remove generated source files.
func (b Build) WithListCache() Build {
	if b.Context == nil {
		b.Context = context.Background()
	}
	b.Context = context.WithValue(b.Context, listCacheKey{}, new(sync.Map))
	return b
}

// List returns the Go package in dir.
func (b Build) List(dir string) (Package, error) {
	if b.Context != nil {
		if cache, ok := b.Context.Value(listCacheKey{}).(*sync.Map); ok {
			key, err := b.listKey(dir, ".")
			if err != nil {
				return Package{}, err
			}
			if v, ok := cache.Load(key); ok {
				pkg := v.(Package)
				pkg.Build = b
				return pkg, nil
			}
			pkg, err := b.Resolve(dir, ".")
			if err == nil {
				cache.Store(key, pkg)
			}
			return pkg, err
		}
	}
	return b.Resolve(dir, ".")
}

// packageFields are the go list fields that fill a Package.
const packageFields = "Dir,ImportPath,Module,GoFiles,TestGoFiles,XTestGoFiles,CgoFiles,Error,DepsErrors"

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

// Match lists the packages that a pattern names in the working directory.
// It leaves errors in a package for go test to report.
func (b Build) Match(pattern string) ([]Package, error) {
	data, err := b.goList("", "-e", "-json=Dir,ImportPath,GoFiles,TestGoFiles,XTestGoFiles,CgoFiles,IgnoredGoFiles", pattern)
	if err != nil {
		return nil, fmt.Errorf("listing %s: %w", pattern, err)
	}
	var pkgs []Package
	for dec := json.NewDecoder(bytes.NewReader(data)); dec.More(); {
		pkg := Package{Build: b}
		if err := dec.Decode(&pkg); err != nil {
			return nil, err
		}
		pkgs = append(pkgs, pkg)
	}
	return pkgs, nil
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
		data, err := b.goList(dir, "-e", "-json="+packageFields, path)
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

// TestFiles selects the package containing source, including external
// tests only when source itself belongs to that package.
func (pkg Package) TestFiles(source string) ([]string, error) {
	var files []string
	if slices.Contains(pkg.XTestGoFiles, source) {
		files = pkg.XTestGoFiles
	} else {
		if len(pkg.CgoFiles) > 0 {
			return nil, fmt.Errorf("cgo unsupported")
		}
		files = slices.Concat(pkg.GoFiles, pkg.TestGoFiles)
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
	// Ask Go for every direct import in one invocation. A generated
	// file can introduce an extra import during a later type check.
	exports := map[string]string{}
	var batch error
	args := []string{"-e", "-deps", "-export", "-json=Export," + packageFields}
	for _, file := range files {
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil || path == "" || strings.HasPrefix(path, "-") {
				continue
			}
			if _, ok := exports[path]; !ok {
				args = append(args, path)
				exports[path] = ""
			}
		}
	}
	if len(exports) > 0 {
		data, err := b.goList(dir, args...)
		batch = err
		key, keyErr := b.listKey(dir, "")
		for dec := json.NewDecoder(bytes.NewReader(data)); ; {
			var pkg struct {
				Package
				Export string
			}
			if dec.Decode(&pkg) != nil {
				break
			}
			exports[pkg.ImportPath] = pkg.Export
			if keyErr == nil {
				key.path = pkg.ImportPath
				listed.Store(key, pkg.Package)
			}
		}
	}
	return importer.ForCompiler(fs, "gc", func(path string) (io.ReadCloser, error) {
		if path == "" || strings.HasPrefix(path, "-") {
			return nil, fmt.Errorf("unsupported import %q", path)
		}
		if name := exports[path]; name != "" {
			return os.Open(name)
		}
		data, err := b.goList(dir, "-export", "-json=false", "-f", "{{.Export}}", path)
		if err == nil && len(bytes.TrimSpace(data)) == 0 {
			err = errors.New("no export data")
		}
		if err != nil {
			return nil, fmt.Errorf("loading %s: %w", path, errors.Join(err, batch))
		}
		return os.Open(strings.TrimSpace(string(data)))
	})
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

// goList runs go list with the context and flags of b. Every go list call
// goes through here.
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
		cmd.Env = append(cmd.Env, envFrom(settings())...)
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

// flagsFrom selects the go build flags that change which files and
// export data belong to a package.
func flagsFrom(settings []debug.BuildSetting) []string {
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
	return flags
}

// LinkerSets reports whether this binary was linked with a -X flag for the
// string variable name, such as example.com/app.version. The go command
// leaves -ldflags out of the build info under -trimpath.
func LinkerSets(name string) bool { return !Installed && linkerVars()[name] }

var linkerVars = sync.OnceValue(func() map[string]bool {
	vars := map[string]bool{}
	for _, s := range settings() {
		if s.Key == "-ldflags" {
			for _, name := range linkerVarsFrom(s.Value) {
				vars[name] = true
			}
		}
	}
	return vars
})

// linkerVarsFrom returns the variables that a value of -ldflags sets. The
// value is a list of flags, which can have quotes around each and a package
// pattern in front of the first.
func linkerVarsFrom(ldflags string) []string {
	ldflags = strings.TrimSpace(ldflags)
	if !strings.HasPrefix(ldflags, "-") {
		_, ldflags, _ = strings.Cut(ldflags, "=")
	}
	// The go command could not have linked with a value it cannot split.
	args, _ := splitQuoted(ldflags)
	var names []string
	set := false // the previous flag was -X without a value
	for _, arg := range args {
		if !set {
			flag, value, joined := strings.Cut(arg, "=")
			if flag != "-X" && flag != "--X" {
				continue
			}
			if !joined {
				set = true
				continue
			}
			arg = value
		}
		set = false
		name, _, _ := strings.Cut(arg, "=")
		names = append(names, name)
	}
	return names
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
	var env []string
	for _, s := range settings {
		if slices.Contains(targetSettings, s.Key) {
			env = append(env, s.Key+"="+s.Value)
		}
	}
	return env
}
