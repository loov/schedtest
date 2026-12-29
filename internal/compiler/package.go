package compiler

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// input pairs a source file with its name for package checking.
type input struct {
	name string
	data []byte
}

// InputFile reports whether schedgen should read in as one file. An
// overlay can supply a Go file that does not exist on disk.
func InputFile(in string) bool {
	info, err := os.Stat(in)
	if err != nil {
		return os.IsNotExist(err) && strings.HasSuffix(in, ".go")
	}
	return !info.IsDir()
}

// load uses Go's build constraints to select files and excludes stale
// generated declarations during regeneration.
func load(build gosource.Build, in, out string, tests bool) ([]input, string, error) {
	if tests && !strings.HasSuffix(out, "_test.go") {
		return nil, "", fmt.Errorf("schedgen: -tests requires a _test.go output")
	}
	if InputFile(in) {
		// Resolve imports in the file's module, not the working directory's.
		data, err := build.ReadFile(in)
		return []input{{in, data}}, filepath.Dir(in), err
	}
	pkg, err := build.List(in)
	if err != nil {
		return nil, "", err
	}
	return loadFiles(pkg, out, tests, nil)
}

// loadFiles selects the package files and optional tests, excluding the
// previous output.
func loadFiles(pkg gosource.Package, out string, tests bool, inputs map[string][]byte) ([]input, string, error) {
	if len(pkg.CgoFiles) != 0 {
		return nil, "", fmt.Errorf("schedgen: cgo packages unsupported")
	}
	// Compare files rather than paths, since go list reports the package
	// directory with symlinks resolved. An output that only an -overlay
	// holds has just the path.
	dst, _ := os.Stat(out)
	path, _ := filepath.Abs(out)
	if tests && inputs == nil {
		// Callers supplying inputs have checked the external tests.
		if err := externalDirectives(pkg); err != nil {
			return nil, "", err
		}
	}
	if tests {
		pkg.GoFiles = append(pkg.GoFiles, pkg.TestGoFiles...)
	}
	var files []input
	for _, base := range pkg.GoFiles {
		name := filepath.Join(pkg.Dir, base)
		if name == path {
			continue
		}
		if dst != nil {
			if info, err := os.Stat(name); err == nil && os.SameFile(info, dst) {
				continue
			}
		}
		data, ok := inputs[base]
		if !ok {
			var err error
			data, err = pkg.Build.ReadFile(name)
			if err != nil {
				return nil, "", err
			}
		}
		files = append(files, input{name, data})
	}
	if len(files) == 0 {
		return nil, "", fmt.Errorf("schedgen: no Go sources in %s", pkg.Dir)
	}
	return files, pkg.Dir, nil
}

// externalDirectives rejects directives in external test files. The
// generated file belongs to the package under test, so an external test
// package cannot use its declarations, and generation would ignore them.
// Contract directives are for the interpreter, which reads external tests.
func externalDirectives(pkg gosource.Package) error {
	for _, base := range pkg.XTestGoFiles {
		name := filepath.Join(pkg.Dir, base)
		data, err := pkg.Build.ReadFile(name)
		if err != nil {
			return err
		}
		if err := checkExternalDirectives(name, data); err != nil {
			return err
		}
	}
	return nil
}

func checkExternalDirectives(name string, data []byte) error {
	fs, file := parseDirectives(name, data)
	if file == nil {
		return nil
	}
	if err := gosource.CheckDirectives(fs, file); err != nil {
		return err
	}
	for _, group := range file.Comments {
		for _, c := range group.List {
			switch tag, _, _ := gosource.Directive(c.Text); tag {
			case "actor", "atomic", "native", "queued", "scenario", "state":
				return fmt.Errorf("schedgen: %v: external test packages cannot hold //schedtest:%s; move it to a test file of the package", fs.Position(c.Pos()), tag)
			}
		}
	}
	return nil
}
