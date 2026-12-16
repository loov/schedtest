// Package gosource selects files and dependencies for the Go source tools.
package gosource

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Package contains the files selected by the Go tool for this build.
type Package struct {
	Dir, ImportPath                              string
	Module                                       *struct{ Path string }
	GoFiles, TestGoFiles, XTestGoFiles, CgoFiles []string
}

// List returns the Go package selected by the build settings in dir.
func List(dir string) (Package, error) { return Resolve(dir, ".") }

// Resolve asks Go which files belong to path in the current build.
func Resolve(dir, path string) (Package, error) {
	var pkg Package
	cmd := exec.Command("go", "list", "-e", "-json=Dir,ImportPath,Module,GoFiles,TestGoFiles,XTestGoFiles,CgoFiles", path)
	cmd.Dir = dir
	data, err := cmd.Output()
	if err != nil {
		return pkg, fmt.Errorf("loading %s: %w", dir, err)
	}
	err = json.Unmarshal(data, &pkg)
	return pkg, err
}

// TestFiles selects the package containing source, including external
// tests only when source itself belongs to that package.
func (pkg Package) TestFiles(source string) ([]string, error) {
	var files []string
	if slices.Contains(pkg.XTestGoFiles, source) {
		files = pkg.XTestGoFiles
	} else {
		if len(pkg.CgoFiles) > 0 {
			return nil, fmt.Errorf("model: cgo unsupported")
		}
		files = slices.Concat(pkg.GoFiles, pkg.TestGoFiles)
	}
	if !slices.Contains(files, source) {
		return nil, fmt.Errorf("model: %s is not active in %s", source, pkg.Dir)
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
	args := []string{"list", "-e", "-deps", "-export", "-f", "{{.ImportPath}}\t{{.Export}}"}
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
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		if data, err := cmd.Output(); err == nil {
			for line := range strings.SplitSeq(string(data), "\n") {
				if path, name, ok := strings.Cut(line, "\t"); ok {
					exports[path] = name
				}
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
		cmd := exec.Command("go", "list", "-export", "-f", "{{.Export}}", path)
		cmd.Dir = dir
		data, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("loading %s: %w", path, err)
		}
		return os.Open(strings.TrimSpace(string(data)))
	})
}
