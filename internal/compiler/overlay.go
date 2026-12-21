package compiler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/gosource"
)

// Overlay names the go build overlay files for one test run. An empty path
// means that no file needs replacing.
type Overlay struct {
	Tests  string // for go test
	Source string // for the interpreter: Tests without the compiled blocks
	Blocks int    // compiled interpreter blocks in Tests
}

// TestOverlay prepares go build overlays in the caller's temporary
// directory. With compiled, it adds compiled interpreter blocks.
func TestOverlay(build gosource.Build, pattern, dir string, compiled bool) (o Overlay, err error) {
	pkgs, err := build.Match(pattern)
	if err != nil {
		return o, err
	}
	replace := make(map[string]string)
	for _, pkg := range pkgs {
		if err := generateOverlay(build, pkg, dir, replace); err != nil {
			return o, err
		}
	}
	if o.Source, err = writeOverlay(filepath.Join(dir, "source.json"), replace); err != nil {
		return o, err
	}
	o.Tests = o.Source
	if !compiled {
		return o, nil
	}
	// The package may call constructors that exist only in the overlay.
	if o.Source != "" {
		build.Flags = append(slices.Clone(build.Flags), "-overlay="+o.Source)
	}
	for _, pkg := range pkgs {
		pkg.Build = build
		n, err := compileBlocks(pkg, dir, replace)
		if err != nil {
			return o, err
		}
		o.Blocks += n
	}
	if o.Blocks > 0 {
		o.Tests, err = writeOverlay(filepath.Join(dir, "overlay.json"), replace)
	}
	return o, err
}

// writeOverlay writes an overlay file unless there is nothing to replace.
func writeOverlay(path string, replace map[string]string) (string, error) {
	if len(replace) == 0 {
		return "", nil
	}
	data, err := json.Marshal(struct{ Replace map[string]string }{replace})
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, data, 0600)
}

// generateOverlay stages the generated plans and native wrappers that pkg
// needs.
func generateOverlay(build gosource.Build, pkg gosource.Package, dir string, replace map[string]string) error {
	needed, native, err := needsOverlay(pkg)
	if err != nil {
		return err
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
			return err
		}
		edits := make(map[string][]byte)
		if _, err := (Options{Build: build, rewritten: edits}).build(files, pkg.Dir); err != nil {
			return err
		}
		for dst, code := range edits {
			if err := stage(dir, dst, code, replace); err != nil {
				return err
			}
		}
	}
	if !needed {
		return nil
	}
	files, _, err := loadFiles(pkg, dst, true)
	if err != nil {
		return err
	}
	code, err := (Options{Build: build, Tests: true}).build(files, pkg.Dir)
	if err != nil {
		return err
	}
	return stage(dir, dst, code, replace)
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
	// Generation reads the package files and its internal tests. Native
	// rewrites apply to test files only.
	for i, base := range slices.Concat(pkg.TestGoFiles, pkg.GoFiles) {
		test := i < len(pkg.TestGoFiles)
		data, err := os.ReadFile(filepath.Join(pkg.Dir, base))
		if err != nil {
			return false, false, err
		}
		if bytes.HasPrefix(data, []byte(header)) {
			custom = custom || base != DefaultOutput
			continue
		}
		conflict = conflict || base == DefaultOutput
		gen, nat, err := directives(filepath.Join(pkg.Dir, base), data)
		if err != nil {
			return false, false, err
		}
		generate = generate || gen
		native = native || nat && test
	}
	if err := externalDirectives(pkg); err != nil {
		return false, false, err
	}
	generate = generate && !custom
	if generate && conflict {
		return false, false, fmt.Errorf("refusing to shadow %s", filepath.Join(pkg.Dir, DefaultOutput))
	}
	return generate, native, nil
}

// directives reads directives the way the generator does: actor, scenario and
// state tags count only in declaration doc comments, and examples inside
// string literals never count. A detached tag would be ignored by the
// generator, so it is reported instead.
func directives(name string, data []byte) (generate, native bool, err error) {
	if !bytes.Contains(data, []byte("//schedtest:")) {
		return false, false, nil
	}
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, name, data, parser.ParseComments)
	if err != nil {
		// go test reports the syntax error with the rest of the build.
		return false, false, nil
	}
	attached := map[*ast.Comment]bool{}
	attach := func(doc *ast.CommentGroup, tags ...string) {
		if doc == nil {
			return
		}
		for _, c := range doc.List {
			for _, tag := range tags {
				if c.Text == "//schedtest:"+tag {
					attached[c] = true
				}
			}
		}
	}
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			attach(d.Doc, "actor", "scenario")
		case *ast.GenDecl:
			if d.Tok == token.TYPE {
				attach(d.Doc, "state")
				for _, spec := range d.Specs {
					attach(spec.(*ast.TypeSpec).Doc, "state")
				}
			}
		}
	}
	for _, group := range file.Comments {
		for _, c := range group.List {
			switch {
			case c.Text == "//schedtest:native":
				native = true
			case strings.HasPrefix(c.Text, "//schedtest:scenario "):
				generate = true
			case c.Text == "//schedtest:actor" || c.Text == "//schedtest:state" || c.Text == "//schedtest:scenario":
				if !attached[c] {
					return false, false, fmt.Errorf("%v: %s must be in the doc comment of its declaration", fs.Position(c.Pos()), c.Text)
				}
				generate = true
			}
		}
	}
	return generate, native, nil
}

// compileBlocks adds compiled interpreter blocks for the package's scenarios
// to the test overlay and returns how many it compiled.
func compileBlocks(pkg gosource.Package, dir string, replace map[string]string) (int, error) {
	if replace[filepath.Join(pkg.Dir, DefaultOutput)] != "" {
		// List the package again to include the generated file.
		var err error
		if pkg, err = pkg.Build.List(pkg.Dir); err != nil {
			return 0, err
		}
	}
	total := 0
	for i, files := range [][]string{pkg.TestGoFiles, pkg.XTestGoFiles} {
		if len(files) == 0 {
			continue
		}
		paths, err := pkg.TestFiles(files[0])
		if err != nil {
			return 0, err
		}
		code, n, err := schedtest.GenerateBlocksContext(pkg.Build.Context, pkg.Dir, paths, pkg.Build.Flags...)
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
