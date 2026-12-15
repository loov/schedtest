// Package gosource selects files and dependencies for the Go source tools.
package gosource

import (
	"encoding/json"
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Package contains the files selected by the Go tool for this build.
type Package struct {
	Dir                                          string
	GoFiles, TestGoFiles, XTestGoFiles, CgoFiles []string
}

func List(dir string) (Package, error) {
	var pkg Package
	cmd := exec.Command("go", "list", "-e", "-json=Dir,GoFiles,TestGoFiles,XTestGoFiles,CgoFiles", ".")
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
func Importer(dir string, fs *token.FileSet) types.Importer {
	return importer.ForCompiler(fs, "gc", func(path string) (io.ReadCloser, error) {
		if path == "" || strings.HasPrefix(path, "-") {
			return nil, fmt.Errorf("unsupported import %q", path)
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
