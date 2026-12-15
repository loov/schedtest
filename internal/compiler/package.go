package compiler

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/loov/schedtest/internal/gosource"
)

type input struct {
	name string
	data []byte
}

// Let Go apply build constraints. Exclude the output so stale declarations
// cannot interfere with regeneration.
func load(in, out string, tests bool) ([]input, string, error) {
	info, err := os.Stat(in)
	if err != nil {
		return nil, "", err
	}
	if !info.IsDir() {
		data, err := os.ReadFile(in)
		return []input{{in, data}}, "", err
	}
	pkg, err := gosource.List(in)
	if err != nil {
		return nil, "", err
	}
	return packageInfo(pkg).load(out, tests)
}

type packageInfo gosource.Package

func (pkg packageInfo) load(out string, tests bool) ([]input, string, error) {
	if len(pkg.CgoFiles) != 0 {
		return nil, "", fmt.Errorf("schedgen: cgo packages unsupported")
	}
	dst, err := filepath.Abs(out)
	if err != nil {
		return nil, "", err
	}
	if tests {
		pkg.GoFiles = append(pkg.GoFiles, pkg.TestGoFiles...)
	}
	var files []input
	for _, base := range pkg.GoFiles {
		name := filepath.Join(pkg.Dir, base)
		if name == dst {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, "", err
		}
		files = append(files, input{name, data})
	}
	if len(files) == 0 {
		return nil, "", fmt.Errorf("schedgen: no Go sources in %s", pkg.Dir)
	}
	return files, pkg.Dir, nil
}
