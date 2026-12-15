package compiler

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	cmd := exec.Command("go", "list", "-e", "-json", ".")
	cmd.Dir = in
	data, err := cmd.Output()
	if err != nil {
		return nil, "", fmt.Errorf("loading %s: %w", in, err)
	}
	var pkg packageInfo
	if err = json.Unmarshal(data, &pkg); err != nil {
		return nil, "", err
	}
	return pkg.load(out, tests)
}

type packageInfo struct {
	Dir                            string
	GoFiles, TestGoFiles, CgoFiles []string
}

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

// PackageFiles selects the active files in the same package as source.
func PackageFiles(dir, source string) ([]string, error) {
	cmd := exec.Command("go", "list", "-e", "-json", ".")
	cmd.Dir = dir
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var pkg struct{ GoFiles, TestGoFiles, XTestGoFiles, CgoFiles []string }
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil, err
	}
	files := append(pkg.GoFiles, pkg.TestGoFiles...)
	if slices.Contains(pkg.XTestGoFiles, source) {
		files = pkg.XTestGoFiles
	} else if len(pkg.CgoFiles) > 0 {
		return nil, fmt.Errorf("model: cgo unsupported")
	}
	if !slices.Contains(files, source) {
		return nil, fmt.Errorf("model: %s is not active in %s", source, dir)
	}
	for i, f := range files {
		files[i] = filepath.Join(dir, f)
	}
	return files, nil
}
