package main

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// goTestFlags holds the flags of go test. The value tells whether a flag
// needs one, which can be the next argument. TestGoTestFlags compares it
// with the go command.
var goTestFlags = func() map[string]bool {
	flags := map[string]bool{}
	for _, name := range strings.Fields(`a artifacts asan benchmem buildvcs c cover debug-vetconfig debug-vethermetic
		debug-vetprofile failfast fullpath json linkshared modcacherw msan n race short trimpath v work x`) {
		flags[name] = false
	}
	for _, name := range strings.Fields(`C asmflags bench benchtime blockprofile blockprofilerate buildmode compiler
		count covermode coverpkg coverprofile cpu cpuprofile debug-actiongraph debug-runtime-trace debug-trace exec
		fuzz fuzzminimizetime fuzztime gccgoflags gcflags installsuffix ldflags list memprofile memprofilerate mod
		modfile mutexprofile mutexprofilefraction o outputdir overlay p parallel pgo pkgdir run shuffle skip tags
		timeout toolexec trace vet`) {
		flags[name] = true
	}
	return flags
}()

// testFlag is a flag in the arguments for go test. The name has no dashes
// and no "test." prefix, which go test accepts too.
type testFlag struct{ name, value string }

// parseTestFlags returns the flags in args.
func parseTestFlags(args []string) []testFlag {
	var flags []testFlag
	for i := 0; i < len(args); i++ {
		name, ok := strings.CutPrefix(args[i], "-")
		if !ok {
			continue
		}
		name, value, joined := strings.Cut(strings.TrimPrefix(name, "-"), "=")
		name = strings.TrimPrefix(name, "test.")
		if takesValue, known := goTestFlags[name]; known && !joined {
			if !takesValue {
				value = "true"
			} else if i+1 < len(args) {
				i++
				value = args[i]
			}
		}
		flags = append(flags, testFlag{name, value})
	}
	return flags
}

// refusal is a flag that would make a run fail or lose its result.
type refusal struct {
	name string
	when func(mode string, c config, value string) bool
	why  string
}

var refusals = []refusal{
	{"args", always, "would hide the package from go test; pass test binary flags directly"},
	{"overlay", func(_ string, c config, _ string) bool { return c.overlay }, "would replace the generated overlay; add -overlay=false before --"},
	{"run", func(_ string, c config, _ string) bool { return c.filter != "" }, "would replace the pattern of this command"},
	{"skip", func(mode string, _ config, value string) bool { return replays(mode) && value != "" }, "could skip the test of the failure file"},
	{"cpuprofile", profiles, "would hide the profile; use -cpu before --"},
	{"o", profiles, "would move the test binary that the profile needs"},
	{"c", enabled, "would run no test"},
	{"n", enabled, "would run no test"},
	{"list", func(_ string, _ config, value string) bool { return value != "" }, "would run no test"},
	{"C", always, "must be the first go flag; run schedtest in that directory"},
}

func always(string, config, string) bool { return true }

func profiles(mode string, _ config, _ string) bool { return mode == "profile" }

// enabled reports whether value sets a boolean flag. go test reports a value
// that is not a boolean.
func enabled(_ string, _ config, value string) bool {
	on, _ := strconv.ParseBool(value)
	return on
}

// replays reports whether mode runs the test of a failure file.
func replays(mode string) bool { return mode == "replay" || mode == "minimize" }

// checkFlags applies the refusals to the arguments for go test. The last
// use of a flag counts.
func checkFlags(mode string, c config) error {
	last := map[string]string{}
	for _, f := range parseTestFlags(c.goTest) {
		last[f.name] = f.value
	}
	for _, r := range refusals {
		if value, ok := last[r.name]; ok && r.when(mode, c, value) {
			return usageError("schedtest %s: -%s after -- %s", mode, r.name, r.why)
		}
	}
	return nil
}

// packageFlags names the go test flags that change which files or export
// data belong to a package.
var packageFlags = []string{"tags", "mod", "modfile", "overlay", "compiler", "installsuffix", "pkgdir", "race", "msan", "asan"}

// buildFlags picks the flags for go list from the arguments for go test, so
// both see the same files. go list also runs in other directories, so file
// names become absolute.
func buildFlags(args []string) []string {
	var flags []string
	for _, f := range parseTestFlags(args) {
		if !slices.Contains(packageFlags, f.name) {
			continue
		}
		if f.value != "" && (f.name == "modfile" || f.name == "overlay" || f.name == "pkgdir") {
			if path, err := filepath.Abs(f.value); err == nil {
				f.value = path
			}
		}
		flags = append(flags, "-"+f.name+"="+f.value)
	}
	return flags
}
