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

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/gosource"
)

// TestOverlay prepares a go test -overlay file in the caller's temporary
// directory. An empty path means no package needs generation. With compiled,
// blocks counts the compiled interpreter blocks added to the overlay.
func TestOverlay(pattern, dir string, compiled bool) (path string, blocks int, err error) {
	cmd := exec.Command("go", "list", "-e", "-json=Dir,GoFiles,TestGoFiles,XTestGoFiles,CgoFiles", pattern)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return "", 0, fmt.Errorf("listing %s: %w", pattern, err)
	}
	replace := make(map[string]string)
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var pkg gosource.Package
		if err := dec.Decode(&pkg); err != nil {
			return "", 0, err
		}
		if compiled {
			n, err := compileBlocks(pkg, dir, replace)
			if err != nil {
				return "", 0, err
			}
			blocks += n
		}
		needed, native, err := needsOverlay(pkg)
		if err != nil {
			return "", 0, err
		}
		dst := filepath.Join(pkg.Dir, DefaultOutput)
		if native {
			// The overlay replaces a generated file, so its stale
			// declarations must not take part in the native pass.
			old := ""
			if needed {
				old = dst
			}
			files, _, err := loadFiles(pkg, old, true)
			if err != nil {
				return "", 0, err
			}
			edits := make(map[string][]byte)
			if _, err := (Options{rewritten: edits}).build(files, pkg.Dir); err != nil {
				return "", 0, err
			}
			for dst, code := range edits {
				if err := stage(dir, dst, code, replace); err != nil {
					return "", 0, err
				}
			}
		}
		if !needed {
			continue
		}
		files, _, err := loadFiles(pkg, dst, true)
		if err != nil {
			return "", 0, err
		}
		code, err := (Options{Tests: true}).build(files, pkg.Dir)
		if err != nil {
			return "", 0, err
		}
		if err := stage(dir, dst, code, replace); err != nil {
			return "", 0, err
		}
	}
	if len(replace) == 0 {
		return "", blocks, nil
	}
	data, err = json.Marshal(struct{ Replace map[string]string }{replace})
	if err != nil {
		return "", 0, err
	}
	path = filepath.Join(dir, "overlay.json")
	return path, blocks, os.WriteFile(path, data, 0600)
}

// stage writes a temporary test file and maps its destination in the build
// overlay. Each destination can have only one replacement.
func stage(dir, dst string, code []byte, replace map[string]string) error {
	if _, ok := replace[dst]; ok {
		return fmt.Errorf("schedtest: %s staged twice in the test overlay", dst)
	}
	f, err := os.CreateTemp(dir, "package*_test.go")
	if err != nil {
		return err
	}
	_, err = f.Write(code)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	replace[dst] = f.Name()
	return nil
}

// needsOverlay inspects package tests for generated plans and native wrappers.
func needsOverlay(pkg gosource.Package) (generate, native bool, err error) {
	var custom, conflict bool
	for _, base := range pkg.TestGoFiles {
		data, err := os.ReadFile(filepath.Join(pkg.Dir, base))
		if err != nil {
			return false, false, err
		}
		if bytes.HasPrefix(data, []byte(header)) {
			custom = custom || base != DefaultOutput
			continue
		}
		conflict = conflict || base == DefaultOutput
		gen, nat := directives(data)
		generate = generate || gen
		native = native || nat
	}
	// Generation and native rewrites type-check the package with its
	// internal tests only, so directives in external tests would be ignored.
	for _, base := range pkg.XTestGoFiles {
		data, err := os.ReadFile(filepath.Join(pkg.Dir, base))
		if err != nil {
			return false, false, err
		}
		if gen, nat := directives(data); gen || nat {
			return false, false, fmt.Errorf("%s: schedtest directives are unsupported in external test packages", filepath.Join(pkg.Dir, base))
		}
	}
	generate = generate && !custom
	if generate && conflict {
		return false, false, fmt.Errorf("refusing to shadow %s", filepath.Join(pkg.Dir, DefaultOutput))
	}
	return generate, native, nil
}

// directives reads directives from Go comments so examples inside raw string
// literals cannot trigger generation.
func directives(data []byte) (generate, native bool) {
	if !bytes.Contains(data, []byte("//schedtest:")) {
		return
	}
	var lex scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(data))
	lex.Init(file, data, func(token.Position, string) {}, scanner.ScanComments)
	for {
		_, tok, text := lex.Scan()
		if tok == token.EOF {
			return
		}
		if tok == token.COMMENT && text == "//schedtest:native" {
			native = true
		}
		if tok == token.COMMENT && (text == "//schedtest:actor" || text == "//schedtest:state" ||
			text == "//schedtest:scenario" || strings.HasPrefix(text, "//schedtest:scenario ")) {
			generate = true
		}
	}
}

// compileBlocks adds compiled interpreter blocks for the package's scenarios
// to the test overlay and returns how many it compiled.
func compileBlocks(pkg gosource.Package, dir string, replace map[string]string) (int, error) {
	total := 0
	for i, files := range [][]string{pkg.TestGoFiles, pkg.XTestGoFiles} {
		if len(files) == 0 {
			continue
		}
		paths, err := pkg.TestFiles(files[0])
		if err != nil {
			return 0, err
		}
		code, n, err := schedtest.GenerateBlocks(pkg.Dir, paths)
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue
		}
		dst := filepath.Join(pkg.Dir, fmt.Sprintf("schedtest_blocks%d_test.go", i))
		if _, err := os.Lstat(dst); !os.IsNotExist(err) {
			return 0, fmt.Errorf("refusing to shadow %s", dst)
		}
		if err := stage(dir, dst, code, replace); err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}
