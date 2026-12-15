package compiler

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

type input struct {
	name string
	data []byte
}

// Let Go apply build constraints. Exclude the output so stale declarations
// cannot interfere with regeneration.
func load(in, out string) ([]input, string, error) {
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
	var pkg struct {
		Dir               string
		GoFiles, CgoFiles []string
	}
	if err = json.Unmarshal(data, &pkg); err != nil {
		return nil, "", err
	}
	if len(pkg.CgoFiles) != 0 {
		return nil, "", fmt.Errorf("schedgen: cgo packages unsupported")
	}
	dst, err := filepath.Abs(out)
	if err != nil {
		return nil, "", err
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
		return nil, "", fmt.Errorf("schedgen: no Go sources in %s", in)
	}
	return files, pkg.Dir, nil
}
