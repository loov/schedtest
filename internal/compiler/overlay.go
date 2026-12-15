package compiler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/scanner"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// TestOverlay prepares a go test -overlay file in the caller's temporary
// directory. An empty path means no package needs generation.
func TestOverlay(pattern, dir string) (string, error) {
	cmd := exec.Command("go", "list", "-e", "-json=Dir,GoFiles,TestGoFiles,CgoFiles", pattern)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("listing %s: %w", pattern, err)
	}
	replace := make(map[string]string)
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var pkg packageInfo
		if err := dec.Decode(&pkg); err != nil {
			return "", err
		}
		needed, err := pkg.needsOverlay()
		if err != nil {
			return "", err
		}
		if !needed {
			continue
		}
		dst := filepath.Join(pkg.Dir, DefaultOutput)
		files, _, err := pkg.load(dst, true)
		if err != nil {
			return "", err
		}
		code, err := (Options{Tests: true}).build(files, pkg.Dir)
		if err != nil {
			return "", err
		}
		name := filepath.Join(dir, fmt.Sprintf("package%d_test.go", len(replace)))
		if err := os.WriteFile(name, code, 0600); err != nil {
			return "", err
		}
		replace[dst] = name
	}
	if len(replace) == 0 {
		return "", nil
	}
	data, err = json.Marshal(struct{ Replace map[string]string }{replace})
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "overlay.json")
	return path, os.WriteFile(path, data, 0600)
}

func (pkg packageInfo) needsOverlay() (bool, error) {
	var needed, conflict bool
	for _, base := range pkg.TestGoFiles {
		data, err := os.ReadFile(filepath.Join(pkg.Dir, base))
		if err != nil {
			return false, err
		}
		if bytes.HasPrefix(data, []byte(header)) {
			// A custom output may have used -state or -native. Use it as is.
			if base != DefaultOutput {
				return false, nil
			}
			continue
		}
		conflict = conflict || base == DefaultOutput
		needed = needed || hasDirective(data)
	}
	if needed && conflict {
		return false, fmt.Errorf("refusing to shadow %s", filepath.Join(pkg.Dir, DefaultOutput))
	}
	return needed, nil
}

// Examples embedded in raw strings are common in tests of the compiler.
func hasDirective(data []byte) bool {
	if !bytes.Contains(data, []byte("//schedtest:")) {
		return false
	}
	var lex scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(data))
	lex.Init(file, data, func(token.Position, string) {}, scanner.ScanComments)
	for {
		_, tok, text := lex.Scan()
		if tok == token.EOF {
			return false
		}
		if tok == token.COMMENT && (text == "//schedtest:actor" || text == "//schedtest:state" ||
			text == "//schedtest:scenario" || strings.HasPrefix(text, "//schedtest:scenario ")) {
			return true
		}
	}
}
