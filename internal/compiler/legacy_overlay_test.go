package compiler

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/gosource"
)

// Keep the combined generator overlay available only to its historical
// tests. The command needs native gates and does not import the runtime.

// Overlay names the go build overlay files for one test run. An empty path
// means that no file needs replacing.
type Overlay struct {
	Tests  string // for go test
	Source string // for the interpreter: Tests without the compiled blocks
	Blocks int    // compiled interpreter blocks in Tests

	// Skipped maps the packages that need plans to the schedgen output under
	// another name that is there to hold them.
	Skipped map[string]string

	// Outdated holds the paths of schedgen output that this run uses
	// although it no longer matches the source. The error tells why the
	// source could not be compared, or is nil if the code differs.
	Outdated map[string]error
}

// BuildOverlay prepares go build overlays for go test in the caller's
// temporary directory. With compiled, it adds compiled interpreter blocks.
func BuildOverlay(build gosource.Build, pattern, dir string, compiled bool) (o Overlay, err error) {
	pkgs, err := build.Match(pattern)
	if err != nil {
		return o, err
	}
	replace := make(map[string]string)
	o.Skipped = make(map[string]string)
	o.Outdated = make(map[string]error)
	for _, pkg := range pkgs {
		custom, err := generateOverlay(build, pkg, dir, replace, o.Outdated)
		if err != nil {
			return o, err
		}
		if custom != "" {
			o.Skipped[pkg.ImportPath] = custom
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
	build = build.WithListCache()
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

// generateOverlay stages the generated plans and native wrappers that pkg
// needs. It returns the name of the custom output that keeps it from
// generating plans, and adds each output of this build that it keeps and that
// does not match the source to outdated.
func generateOverlay(build gosource.Build, pkg gosource.Package, dir string, replace map[string]string, outdated map[string]error) (custom string, err error) {
	data := make(map[string][]byte)
	needed, native, custom, err := needsOverlay(pkg, data)
	if err != nil {
		return "", err
	}
	for _, base := range slices.Concat(pkg.TestGoFiles, pkg.GoFiles) {
		if !generatedFile(data[base]) {
			continue
		}
		if helpersOnly(data[base]) {
			if _, _, ok := parseFlags(data[base]); !ok {
				continue // no telling which types it was made for
			}
		} else if base == DefaultOutput {
			continue // see below
		}
		if current, err := currentPlans(build, pkg, base, data); !current {
			outdated[filepath.Join(pkg.Dir, base)] = err
		}
	}
	// A stale output must stay out of both the native and plan passes.
	var dst string
	if needed {
		dst = filepath.Join(pkg.Dir, DefaultOutput)
	} else if out := data[DefaultOutput]; generatedFile(out) && !helpersOnly(out) {
		// Another output holds plans, but this one can hold more of them.
		current, err := currentPlans(build, pkg, DefaultOutput, data)
		if !current && compiles(build, pkg, DefaultOutput, data) {
			// Nothing will replace the old registration.
			dst = filepath.Join(pkg.Dir, DefaultOutput)
			replace[dst] = ""
		} else if !current {
			outdated[filepath.Join(pkg.Dir, DefaultOutput)] = err
		}
	}
	if !needed && !native {
		return custom, nil
	}
	opts := Options{Build: build, Tests: needed}
	generate := func(out string) ([]byte, error) {
		files, _, err := loadFiles(pkg, out, true, data)
		if err != nil {
			return nil, err
		}
		if native {
			opts.rewritten = make(map[string][]byte)
		}
		return opts.build(files, pkg.Dir)
	}
	code, err := generate(dst)
	if _, clash := errors.AsType[*redeclared](err); err != nil && !clash && needed && helpersOnly(data[DefaultOutput]) {
		// Something may use the encoders or wrappers in the default output.
		// Keep that file and add the plans beside it.
		first := err
		dst = plansBeside(pkg)
		code, err = generate(dst)
		if _, ok := errors.AsType[*redeclared](err); ok {
			// The directives now generate some of the helpers themselves.
			return "", fmt.Errorf("%w\n%s holds helpers from an earlier run of schedgen; regenerate it, or write the helpers to another file with schedgen -out",
				first, filepath.Join(pkg.Dir, DefaultOutput))
		}
	}
	if err != nil {
		return "", err
	}
	for name, edit := range opts.rewritten {
		if err := stage(dir, name, edit, replace); err != nil {
			return "", err
		}
	}
	if needed {
		err = stage(dir, dst, code, replace)
		delete(outdated, dst)
	}
	return custom, err
}

// currentPlans reports whether the code in the file base is what schedgen
// writes now. If the file does not record its flags, it was made with the
// defaults or by an earlier version. Then try each input that -in and -tests
// can select. The error tells why none of them generates plans.
func currentPlans(build gosource.Build, pkg gosource.Package, base string, data map[string][]byte) (bool, error) {
	out := filepath.Join(pkg.Dir, base)
	if opts, in, ok := recorded(data[base], out); ok {
		opts.Build = build
		code, _, err := opts.generate(in, out)
		return err == nil && sameCode(data[base], code), err
	}
	var inputs [][]input
	var first error
	for _, tests := range []bool{true, false} {
		if files, _, err := loadFiles(pkg, out, tests, data); err == nil {
			inputs = append(inputs, files)
		} else if first == nil {
			first = err
		}
	}
	directed := false
	for _, name := range slices.Concat(pkg.TestGoFiles, pkg.GoFiles) {
		if generatedFile(data[name]) {
			continue
		}
		path := filepath.Join(pkg.Dir, name)
		fs, file := parseDirectives(path, data[name])
		if file == nil {
			continue
		}
		if plans, _, _, err := directives(fs, file); err == nil && plans {
			directed = true
			inputs = append(inputs, []input{{path, data[name]}})
		}
	}
	if !directed {
		return false, nil // schedgen has nothing to write plans for
	}
	differs := false
	for _, files := range inputs {
		opts := Options{Build: build, Tests: true, output: out}
		code, err := opts.build(files, pkg.Dir)
		if err == nil && sameCode(data[base], code) {
			return true, nil
		}
		differs = differs || err == nil
		if first == nil {
			first = err
		}
	}
	if differs {
		return false, nil
	}
	return false, first
}

// compiles reports whether the package and its internal tests type-check
// without the file base.
func compiles(build gosource.Build, pkg gosource.Package, base string, data map[string][]byte) bool {
	fs := token.NewFileSet()
	var files []*ast.File
	for _, name := range slices.Concat(pkg.GoFiles, pkg.TestGoFiles) {
		if name == base {
			continue
		}
		file, err := parser.ParseFile(fs, filepath.Join(pkg.Dir, name), data[name], parser.SkipObjectResolution)
		if err != nil {
			return false
		}
		files = append(files, file)
	}
	sizes, err := build.Sizes(pkg.Dir)
	if err != nil {
		return false
	}
	cfg := types.Config{Importer: build.Importer(pkg.Dir, fs, files), Sizes: sizes}
	_, err = cfg.Check(pkg.ImportPath, fs, files, nil)
	return err == nil
}

// needsOverlay inspects package tests for generated plans and native
// wrappers. It leaves plans to schedgen output under another name than
// DefaultOutput and returns that name.
func needsOverlay(pkg gosource.Package, inputs map[string][]byte) (generate, native bool, custom string, err error) {
	var plans, state, conflict, stale bool
	var encoders string // custom output from -state or -native
	output := func(base string, data []byte) {
		if helpersOnly(data) {
			encoders = base
		} else {
			custom = base
		}
	}
	// Generation reads the package files and its internal tests. Native
	// rewrites apply to test files only.
	for i, base := range slices.Concat(pkg.TestGoFiles, pkg.GoFiles) {
		test := i < len(pkg.TestGoFiles)
		data, err := pkg.Build.ReadFile(filepath.Join(pkg.Dir, base))
		if err != nil {
			return false, false, "", err
		}
		inputs[base] = data
		if generatedFile(data) {
			if base == DefaultOutput {
				stale = true
			} else {
				output(base, data)
			}
			continue
		}
		conflict = conflict || base == DefaultOutput
		fs, file := parseDirectives(filepath.Join(pkg.Dir, base), data)
		if file == nil {
			continue
		}
		p, s, n, err := directives(fs, file)
		if err != nil {
			return false, false, "", err
		}
		plans = plans || p
		state = state || s
		native = native || n && test
	}
	// Output for another build keeps the package out of the overlay too,
	// unless this build has a DefaultOutput, which can be out of date.
	for _, base := range pkg.IgnoredGoFiles {
		if base == DefaultOutput || stale {
			continue
		}
		data, err := pkg.Build.ReadFile(filepath.Join(pkg.Dir, base))
		if err != nil {
			return false, false, "", err
		}
		if generatedFile(data) {
			output(base, data)
		}
	}
	if err := externalDirectives(pkg); err != nil {
		return false, false, "", err
	}
	if !plans && custom == "" {
		// The encoders can be the ones that //schedtest:state asks for.
		custom = encoders
	}
	if !plans && !state {
		return false, native, "", nil
	}
	if custom == "" && conflict {
		return false, false, "", fmt.Errorf("refusing to shadow %s", filepath.Join(pkg.Dir, DefaultOutput))
	}
	return custom == "", native, custom, nil
}

// compileBlocks adds compiled interpreter blocks for the package's scenarios
// to the test overlay and returns how many it compiled.
func compileBlocks(pkg gosource.Package, dir string, replace map[string]string) (int, error) {
	// The overlay can add a generated file or delete a stale one.
	changed := false
	for dst, src := range replace {
		if filepath.Dir(dst) == pkg.Dir && (src == "" || !slices.Contains(pkg.TestGoFiles, filepath.Base(dst))) {
			changed = true
		}
	}
	if changed {
		var err error
		if pkg, err = pkg.Build.List(pkg.Dir); err != nil {
			return 0, err
		}
	}
	ctx := pkg.Build.Context
	total := 0
	for i, files := range [][]string{pkg.TestGoFiles, pkg.XTestGoFiles} {
		if len(files) == 0 {
			continue
		}
		paths, err := pkg.TestFiles(files[0])
		if err != nil {
			return 0, err
		}
		code, n, err := schedtest.GenerateBlocksContext(ctx, pkg.Dir, paths, pkg.Build.Flags...)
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
