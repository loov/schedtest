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

// These build flags write files from the go command itself.
var debugOutputs = []string{"debug-actiongraph", "debug-runtime-trace", "debug-trace"}

// checkGoOutputs protects the input and outputs of schedtest from files
// created by go test. The go command itself creates the coverage profile
// and copies the binary. The test binary writes the other profiles, so
// flags after -args can change where those go.
func checkGoOutputs(build gosource.Build, mode, target string, c config, env map[string]string) error {
	// GOFLAGS also applies to go list and to builds in the package
	// directory. Overrides for go test cannot redirect those writes.
	for _, name := range debugOutputs {
		if env[name] != "" {
			return usageError("schedtest %s: -%s in GOFLAGS can overwrite files in other directories; pass it after -- instead", mode, name)
		}
	}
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
		if err := goOutputs(build, mode, target, env, given, check); err != nil {
			return err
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
	// The driver sees every explicit override, even one beyond the
	// point where a custom flag stops the test binary's argument scan.
	// Only defaults without an override are forwarded before the flags.
	forwarded := maps.Clone(driver)
	for _, f := range given {
		if !f.binary {
			delete(forwarded, f.name)
			driver[f.name] = f.value
		}
	}
	// cmd/go tests the raw -o for a directory before joining relative
	// paths to its working directory. That join removes .. before the
	// OS can follow a preceding symlink. An absolute file stays as is.
	out := driver["o"]
	directory := outputDirectory(out)
	if out != "" && !filepath.IsAbs(out) {
		var err error
		out, err = filepath.Abs(out)
		if err != nil {
			return err
		}
	}
	if err := check("o", out); err != nil {
		return err
	}
	for _, name := range debugOutputs {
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
	// Without an explicit output directory Go injects its own working
	// directory before all forwarded flags when a profile needs it.
	if _, explicit := driver["outputdir"]; !explicit && defaultDir {
		forwarded["outputdir"] = "."
	}
	// A profile can leave a test executable in the working directory,
	// independent of -outputdir. With -o set to a directory, go test
	// chooses a name there for each package.
	var pkgs []gosource.Package
	if mode != "profile" && (out == "" && keepBinary || directory) {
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
	// A nonempty final driver profile redirects forwarded profiles to
	// a temporary file. Otherwise the binary can still see an earlier
	// profile if a positional argument stops its flag parsing.
	delete(forwarded, "coverprofile")
	dir := forwarded["outputdir"]
	if dir != "" {
		var err error
		dir, err = filepath.Abs(dir)
		if err != nil {
			return err
		}
	}
	// A zero entry marks a possible end of flag processing. Check
	// each prefix with the same driver defaults.
	for _, f := range append(given, testFlag{}) {
		if f.name == "" {
			if err := binaryOutputs(build, mode, target, forwarded, dir, pkgs, check); err != nil {
				return err
			}
			continue
		}
		if f.name == "coverprofile" && !f.binary && driver["coverprofile"] != "" {
			continue
		}
		forwarded[f.name] = f.value
		if f.name == "outputdir" {
			dir = f.value
			// The driver makes its directory absolute. A relative path
			// after -args starts in each package's directory.
			if !f.binary && dir != "" {
				var err error
				dir, err = filepath.Abs(dir)
				if err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func binaryOutputs(build gosource.Build, mode, target string, flags map[string]string, dir string, pkgs []gosource.Package, check func(name, path string) error) error {
	for _, name := range append(profileFlags, "coverprofile", "test.testlogfile", "artifacts") {
		path := flags[name]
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
		// Coverage teardown and the test log open their paths directly.
		if name != "test.testlogfile" && name != "coverprofile" {
			path = profilePath(dir, path)
			if filepath.IsAbs(dir) {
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
