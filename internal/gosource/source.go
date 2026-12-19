// Package gosource selects files and dependencies for the Go source tools.
package gosource

import (
	"bytes"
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
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Package contains the files selected by the Go tool for this build.
type Package struct {
	Dir, ImportPath                              string
	Module                                       *struct{ Path, GoVersion string }
	GoFiles, TestGoFiles, XTestGoFiles, CgoFiles []string
	Error                                        *struct{ Err string }
	DepsErrors                                   []*struct{ Err string }
}

// List returns the Go package selected by the build settings in dir.
func List(dir string) (Package, error) { return Resolve(dir, ".") }

// packageFields are the go list fields that fill a Package.
const packageFields = "Dir,ImportPath,Module,GoFiles,TestGoFiles,XTestGoFiles,CgoFiles,Error,DepsErrors"

// listed holds the packages that an Importer's go list call already
// described, keyed by directory and import path, so that Resolve need
// not start go again for each of them. Like the loaders that use it, it
// assumes the files do not change while the process runs.
var listed sync.Map // dir + "\x00" + import path → Package

// Resolve asks Go which files belong to path in the current build.
func Resolve(dir, path string) (Package, error) {
	var pkg Package
	if cached, ok := listed.Load(dir + "\x00" + path); ok {
		pkg = cached.(Package)
	} else {
		data, err := goList(dir, "-e", "-json="+packageFields, path)
		if err != nil {
			return pkg, fmt.Errorf("loading %s from %s: %w", path, dir, err)
		}
		if err := json.Unmarshal(data, &pkg); err != nil {
			return pkg, fmt.Errorf("loading %s from %s: %w", path, dir, err)
		}
	}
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

// Importer resolves the module's actual dependencies, including local
// replace directives. Keep it scoped to one type-checking session.
func Importer(dir string, fs *token.FileSet, files []*ast.File) types.Importer {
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
		data, err := goList(dir, args...)
		batch = err
		for dec := json.NewDecoder(bytes.NewReader(data)); ; {
			var pkg struct {
				Package
				Export string
			}
			if dec.Decode(&pkg) != nil {
				break
			}
			exports[pkg.ImportPath] = pkg.Export
			listed.Store(dir+"\x00"+pkg.ImportPath, pkg.Package)
		}
	}
	return importer.ForCompiler(fs, "gc", func(path string) (io.ReadCloser, error) {
		if path == "" || strings.HasPrefix(path, "-") {
			return nil, fmt.Errorf("unsupported import %q", path)
		}
		if name := exports[path]; name != "" {
			return os.Open(name)
		}
		data, err := goList(dir, "-export", "-f", "{{.Export}}", path)
		if err == nil && len(bytes.TrimSpace(data)) == 0 {
			err = errors.New("no export data")
		}
		if err != nil {
			return nil, fmt.Errorf("loading %s: %w", path, errors.Join(err, batch))
		}
		return os.Open(strings.TrimSpace(string(data)))
	})
}

// goList runs go list with the build flags of the running binary. Every
// go list call goes through here, so the interpreter selects the same
// files that were compiled into the test.
func goList(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", slices.Concat([]string{"list"}, buildFlags(), args)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), buildEnv()...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
		return data, err
	}
	return data, nil
}

var settings = sync.OnceValue(func() []debug.BuildSetting {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return nil
	}
	return info.Settings
})

func buildFlags() []string { return flagsFrom(settings()) }
func buildEnv() []string   { return envFrom(settings()) }

// flagsFrom selects the go build flags that change which files and
// export data belong to a package.
func flagsFrom(settings []debug.BuildSetting) []string {
	var flags []string
	for _, s := range settings {
		switch s.Key {
		case "-tags":
			flags = append(flags, "-tags="+s.Value)
		case "-race", "-msan", "-asan":
			if s.Value == "true" {
				flags = append(flags, s.Key)
			}
		}
	}
	return flags
}

// envFrom selects the environment that changes file selection.
func envFrom(settings []debug.BuildSetting) []string {
	var env []string
	for _, s := range settings {
		switch s.Key {
		case "CGO_ENABLED", "GOEXPERIMENT":
			env = append(env, s.Key+"="+s.Value)
		}
	}
	return env
}
