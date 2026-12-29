package main

import (
	"cmp"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
)

// profileFlags are the flags for which go test supplies a default
// output directory to the test binary.
var profileFlags = []string{"blockprofile", "cpuprofile", "memprofile", "mutexprofile", "trace"}

// checkGoOutputs protects the input and outputs of schedtest from files
// created by go test. The go command itself creates the coverage profile
// and copies the binary. The test binary writes the other profiles, so
// flags after -args can change where those go.
func checkGoOutputs(build gosource.Build, mode, target string, c config, env map[string]string) error {
	check := func(name, path string) error {
		if path == "" {
			return nil
		}
		for _, protected := range []string{c.input, c.out, c.cpu} {
			if protected == "" {
				continue
			}
			same, err := sameOutput(path, protected)
			if err != nil {
				return err
			}
			if same {
				return usageError("schedtest %s: -%s would overwrite %s", mode, name, protected)
			}
		}
		return nil
	}
	// As in checkFlags, check both ways of passing -test.v and every
	// point where a custom flag could stop the test binary's parsing.
	for _, strip := range []bool{false, true} {
		if strip && !jsonOutput(env, c.goTest) {
			break
		}
		given, _ := testFlags(c.goTest, strip)
		for i, f := range append(given, testFlag{}) {
			if f.name == "" {
				if err := goOutputs(build, mode, target, env, given[:i], check); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func goOutputs(build gosource.Build, mode, target string, env map[string]string, given []testFlag, check func(name, path string) error) error {
	driver := map[string]string{}
	maps.Copy(driver, env)
	if mode == "profile" {
		// The command supplies private paths and refuses overrides.
		delete(driver, "o")
		delete(driver, "cpuprofile")
	}
	for _, f := range given {
		if !f.binary {
			driver[f.name] = f.value
		}
	}
	for _, name := range []string{"o", "debug-actiongraph", "debug-runtime-trace", "debug-trace"} {
		if err := check(name, driver[name]); err != nil {
			return err
		}
	}
	if path := driver["coverprofile"]; path != "" {
		if !filepath.IsAbs(path) {
			path = filepath.Join(driver["outputdir"], path)
		}
		if err := check("coverprofile", path); err != nil {
			return err
		}
	}

	// Go passes -outputdir as an absolute path, defaulting to the
	// command's directory for profiles. A relative directory passed
	// directly to the binary starts in each package instead.
	dir, explicit := driver["outputdir"]
	if dir != "" {
		var err error
		dir, err = filepath.Abs(dir)
		if err != nil {
			return err
		}
	}
	defaultDir := mode == "profile" || enabled(mode, config{}, driver["artifacts"])
	keepBinary := false
	for _, name := range profileFlags {
		if driver[name] != "" {
			defaultDir = true
			if name != "trace" {
				keepBinary = true
			}
		}
	}
	// An explicit -outputdir= suppresses injection of the default.
	packageDir := dir == "" && (explicit || !defaultDir)
	// A profile can leave a test executable in the working directory,
	// independent of -outputdir. With -o set to a directory, go test
	// chooses a name there for each package.
	var pkgs []gosource.Package
	if out := driver["o"]; mode != "profile" && (out == "" && keepBinary || outputDirectory(out)) {
		var err error
		pkgs, err = build.Match(target)
		if err != nil {
			return err
		}
		for _, pkg := range pkgs {
			if err := check("o", filepath.Join(out, testBinaryName(pkg))); err != nil {
				return err
			}
		}
	}
	// A coverage profile set by go test is merged from a temporary
	// file. Only a separate -test.coverprofile can name another file.
	delete(driver, "coverprofile")
	for _, f := range given {
		if f.binary {
			driver[f.name] = f.value
			if f.name == "outputdir" {
				dir, packageDir = f.value, !filepath.IsAbs(f.value)
			}
		}
	}
	for _, name := range append(profileFlags, "coverprofile", "test.testlogfile", "artifacts") {
		path := driver[name]
		if name == "artifacts" {
			if !enabled(mode, config{}, path) {
				continue
			}
			// testing creates the directory before running any test.
			path = "_artifacts"
		}
		if path == "" {
			continue
		}
		if filepath.IsAbs(path) {
			if err := check(name, path); err != nil {
				return err
			}
			continue
		}
		if name != "test.testlogfile" {
			path = profilePath(dir, path)
			if !packageDir {
				if err := check(name, path); err != nil {
					return err
				}
				continue
			}
		}
		if pkgs == nil {
			var err error
			pkgs, err = build.Match(target)
			if err != nil {
				return err
			}
		}
		for _, pkg := range pkgs {
			if err := check(name, profilePath(pkg.Dir, path)); err != nil {
				return err
			}
		}
	}
	return nil
}

func outputDirectory(out string) bool {
	if out == "" {
		return false
	}
	if strings.HasSuffix(filepath.ToSlash(out), "/") {
		return true
	}
	fi, err := os.Stat(out)
	return err == nil && fi.IsDir()
}

// Like cmd/go, use the last path element before a major version
// suffix. A command given source files uses the declared package name.
func testBinaryName(pkg gosource.Package) string {
	name := path.Base(pkg.ImportPath)
	if pkg.ImportPath == "command-line-arguments" {
		name = pkg.Name
	} else if v, ok := strings.CutPrefix(name, "v"); ok && pkg.Module != nil && name != pkg.ImportPath &&
		v != "" && v != "1" && v[0] != '0' && strings.Trim(v, "0123456789") == "" {
		name = path.Base(path.Dir(pkg.ImportPath))
	}
	if cmp.Or(os.Getenv("GOOS"), runtime.GOOS) == "windows" {
		return name + ".test.exe"
	}
	return name + ".test"
}

// profilePath follows testing.toOutputDir. Leave .. in place so the OS
// resolves any preceding symbolic link before it processes the parent.
func profilePath(dir, name string) string {
	if dir == "" || os.IsPathSeparator(name[0]) || filepath.VolumeName(name) != "" {
		return name
	}
	return dir + string(os.PathSeparator) + name
}
