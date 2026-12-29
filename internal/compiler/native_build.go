package compiler

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/loov/schedtest/internal/gosource"
)

// NativeOverlay stages only the native method gates requested in test
// files. A package without gates needs no type checking or generated file.
// The host and the compiled child must see the same rewritten calls.
func NativeOverlay(build gosource.Build, pattern, dir string) (string, error) {
	pkgs, err := build.Match(pattern)
	if err != nil {
		return "", err
	}
	replace := make(map[string]string)
	for _, pkg := range pkgs {
		if err := stageNative(pkg, dir, replace); err != nil {
			return "", err
		}
	}
	if len(replace) == 0 {
		return "", nil
	}
	// stageNative read through the caller's overlay. Only supersede
	// those files whose replacement source now includes a gate.
	files, err := build.OverlayFiles()
	if err != nil {
		return "", err
	}
	for name, path := range files {
		if _, staged := replace[name]; !staged {
			replace[name] = path
		}
	}
	return writeOverlay(filepath.Join(dir, "native.json"), replace)
}

func stageNative(pkg gosource.Package, dir string, replace map[string]string) (err error) {
	defer catchDiagnostic(&err)
	data := make(map[string][]byte)
	native := false
	for i, base := range slices.Concat(pkg.GoFiles, pkg.TestGoFiles, pkg.XTestGoFiles) {
		name := filepath.Join(pkg.Dir, base)
		src, err := pkg.Build.ReadFile(name)
		if err != nil {
			return err
		}
		// Old commands replaced plans in the default file. Running that
		// file unchanged can test a different version of the scenario.
		if generatedFile(src) && !helpersOnly(src) {
			return fmt.Errorf("%s:1: saved schedgen plan may be stale; migrate to RunTest or check the plan with schedgen -check and use -overlay=false", name)
		}
		if i >= len(pkg.GoFiles)+len(pkg.TestGoFiles) {
			if err := checkExternalDirectives(name, src); err != nil {
				return err
			}
			continue
		}
		data[base] = src
		fs, file := parseDirectives(name, src)
		if file == nil {
			continue
		}
		_, _, gates, err := directives(fs, file)
		if err != nil {
			return err
		}
		native = native || gates
	}
	if !native {
		return nil
	}
	inputs, _, err := loadFiles(pkg, "", true, data)
	if err != nil {
		return err
	}
	s := source{Options: Options{Build: pkg.Build, rewritten: make(map[string][]byte)}}
	if _, _, err := s.read(inputs, pkg.Dir); err != nil {
		return err
	}
	s.rewriteNative(inputs)
	for name, edit := range s.rewritten {
		if err := stage(dir, name, edit, replace); err != nil {
			return err
		}
	}
	return nil
}
