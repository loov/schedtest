package main

import (
	"context"
	"go/build"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/gosource"
)

// goTestFlags holds the flags of go test. The value tells whether a flag
// needs one, which can be the next argument. TestGoTestFlags compares it
// with the go command.
var goTestFlags = func() map[string]bool {
	flags := maps.Clone(command.TestFlags)
	for _, name := range strings.Fields(`a asan buildvcs c cover debug-vetconfig debug-vethermetic
 debug-vetprofile json linkshared modcacherw msan n race trimpath work x`) {
		flags[name] = false
	}
	for _, name := range strings.Fields(`C asmflags buildmode compiler covermode coverpkg
 exec gccgoflags gcflags installsuffix ldflags mod modfile o overlay
 p pgo pkgdir tags toolexec vet`) {
		flags[name] = true
	}
	for _, name := range debugOutputs {
		flags[name] = true
	}
	return flags
}()

// testFlag is a flag in the arguments for go test. The name has no dashes
// and drops "test." for flags go test accepts too. The zero value marks
// a possible end of the flags at a custom argument.
type testFlag struct {
	name, value string
	index       int  // index of the flag before -args
	binary      bool // passed directly to the test binary after -args
}

// parseTestFlags returns the flags in args, which follow the package. The
// test binary gets the flags that go test does not know and everything
// after -args, where only its own flags with the "test." prefix count. An
// argument that is neither a flag nor a value stops the test binary from
// reading more of them. Return stray for a positional argument before
// -args or a flag with an ambiguous argument after it.
func parseTestFlags(args []string) ([]testFlag, string) {
	return testFlags(args, false)
}

func testFlags(args []string, json bool) (flags []testFlag, stray string) {
	size := len(args)
	binary := false // after -args
	custom := false // the previous argument reaching the binary may take a value
	for len(args) > 0 {
		index := size - len(args)
		arg := args[0]
		args = args[1:]
		if arg == "--" || !binary && (arg == "-args" || arg == "--args") {
			if arg == "--" {
				if !custom {
					return flags, ""
				}
				// A string flag can consume the terminator.
				custom = false
			}
			if json && !binary {
				// go test removes these exact arguments even after
				// -args, before the binary can consume flag values.
				args = slices.DeleteFunc(slices.Clone(args), func(s string) bool {
					return strings.HasPrefix(s, "-test.v=")
				})
			}
			binary = true
			continue
		}
		if !isFlag(arg) {
			if binary {
				return flags, ""
			}
			return flags, arg
		}
		name, value, joined := strings.Cut(strings.TrimPrefix(arg[1:], "-"), "=")
		if name == "?" && !binary && !joined {
			name = "help" // go test accepts -? and --? too
		}
		short := strings.TrimPrefix(name, "test.")
		takesValue, known := goTestFlags[short]
		private := name == "test.fuzzworker" || name == "test.testlogfile"
		if private {
			// Private testing flags. Only the prefixed spelling
			// belongs to the test binary.
			short, takesValue, known = name, name == "test.testlogfile", true
			// The driver treats this as an unknown flag. It can act on
			// a following flag that the binary would consume as a path.
			if !binary && takesValue && !joined && len(args) > 0 && (isFlag(args[0]) || args[0] == "--") {
				return flags, arg
			}
		} else if short != name {
			takesValue, known = command.TestFlags[short]
		} else if name == "h" || name == "help" {
			// Both go test and the test binary recognize these.
			known = true
		} else if binary {
			known = false
		}
		// A custom string flag can swallow one forwarded flag while a
		// boolean leaves it in place. A later profile then sees a different
		// directory, or a later directory applies to a different profile.
		// A swallowed -test.fuzz= can also make a fuzz worker lose its
		// request environment. Checking prefixes cannot distinguish these parses.
		if custom && known && (short == "fuzz" || short == "outputdir" ||
			short == "artifacts" || short == "test.testlogfile" ||
			short == "coverprofile" || slices.Contains(profileFlags, short)) {
			return flags, arg
		}
		if binary && custom && known && takesValue && !joined && len(args) > 0 && isFlag(args[0]) {
			// The custom flag could consume this flag and expose its
			// value as another flag. Ask for an unambiguous spelling.
			return flags, arg
		}
		// In JSON mode go test can remove explicit -v flags and
		// inject its own earlier in the argument list. A custom
		// string flag may then consume the terminator after -v.
		_, forwarded := command.TestFlags[short]
		if binary || !known || private || forwarded && !(json && short == "v") {
			custom = !known && !joined
		}
		if !joined {
			// A custom flag may consume the next flag as a value, or
			// leave a positional argument that ends flag parsing.
			if !known && len(args) > 0 {
				flags = append(flags, testFlag{})
			}
			switch {
			case known && !takesValue:
				value = "true"
			case len(args) > 0 && (known || !isFlag(args[0]) && args[0] != "--"):
				if !known {
					custom = false
				}
				value = args[0]
				args = args[1:]
			}
		}
		if known || strings.HasPrefix(name, "schedtest.") {
			flags = append(flags, testFlag{short, value, index, binary})
		}
	}
	return flags, ""
}

// withOverlay replaces the effective build flag, leaving test arguments
// and earlier overrides alone. A later -overlay= would clear the gates.
func withOverlay(args []string, path string) []string {
	flags, _ := parseTestFlags(args)
	for _, f := range slices.Backward(flags) {
		if f.binary || f.name != "overlay" {
			continue
		}
		args = slices.Clone(args)
		if strings.Contains(args[f.index], "=") {
			args[f.index] = "-overlay=" + path
		} else if f.index+1 < len(args) {
			args[f.index+1] = path
		}
		return args
	}
	return append([]string{"-overlay=" + path}, args...)
}

// isFlag reports whether go test reads arg as a flag.
func isFlag(arg string) bool {
	arg, ok := strings.CutPrefix(arg, "-")
	arg = strings.TrimPrefix(arg, "-")
	return ok && arg != "" && arg[0] != '-' && arg[0] != '='
}

// refusal is a flag that would make a run fail or lose its result.
type refusal struct {
	name string
	when func(mode string, c config, value string) bool
	why  string
}

var refusals = []refusal{
	{"run", func(_ string, c config, _ string) bool { return c.filter != nil }, "would replace the pattern of this command"},
	{"bench", func(mode string, _ config, _ string) bool { return replays(mode) }, "would replace the benchmark pattern of this command"},
	{"skip", func(mode string, _ config, value string) bool { return replays(mode) && value != "" }, "could skip the test of the failure file"},
	{"fuzz", func(mode string, _ config, value string) bool { return replays(mode) && value != "" }, "could start fuzzing instead of replaying the saved input"},
	{"schedtest.replay", func(mode string, _ config, _ string) bool { return replays(mode) }, "would replace the schedule of the failure file"},
	{"schedtest.replay-file", func(mode string, _ config, _ string) bool { return replays(mode) }, "would replace the schedule of the failure file"},
	{"cpuprofile", profiles, "would hide the profile; use -cpu before --"},
	{"o", profiles, "would move the test binary that the profile needs"},
	{"h", always, "would run no test"},
	{"help", always, "would run no test"},
	{"c", enabled, "would run no test"},
	{"n", enabled, "would run no test"},
	{"test.fuzzworker", enabled, "would run no test"},
	{"list", func(_ string, _ config, value string) bool { return value != "" }, "would run no test"},
	{"count", func(_ string, _ config, value string) bool {
		n, err := strconv.ParseInt(value, 0, 64)
		return err == nil && n == 0
	}, "would run no test"},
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

// goFlags returns the defaults from GOFLAGS and all linker flags in
// order. Each test package selects its own last matching -ldflags.
func goFlags(ctx context.Context, args []string) (map[string]string, []command.LinkFlag, error) {
	env, err := gosource.Build{Context: ctx}.GOFLAGS()
	if ctx.Err() != nil {
		return nil, nil, errInterrupted
	}
	if err != nil {
		return nil, nil, err
	}
	flags := map[string]string{}
	defaults, _ := parseTestFlags(env)
	for _, f := range defaults {
		flags[f.name] = f.value
		if f.value == "" && f.name != "outputdir" {
			delete(flags, f.name)
		}
	}
	var linker []command.LinkFlag
	given, _ := parseTestFlags(args)
	for _, f := range append(defaults, given...) {
		if f.name != "ldflags" {
			continue
		}
		flag := gosource.LinkFlag(f.value)
		if build.IsLocalImport(flag.Pattern) {
			flag.Local = true
			flag.Pattern, err = filepath.Abs(flag.Pattern)
			if err != nil {
				return nil, nil, err
			}
		}
		linker = append(linker, flag)
	}
	return flags, linker, nil
}

// jsonOutput reports whether go test will write JSON events.
func jsonOutput(env map[string]string, args []string) bool {
	value := env["json"]
	flags, _ := parseTestFlags(args)
	for _, f := range flags {
		if f.name == "json" {
			value = f.value
		}
	}
	on, _ := strconv.ParseBool(value)
	return on
}

// checkFlags applies the refusals to the flags in GOFLAGS and to the
// arguments for go test, which override those.
func checkFlags(mode string, c config, env map[string]string) error {
	// Go 1.28 removes -test.v= arguments in JSON mode. Earlier
	// toolchains leave them in place. The selected go command can
	// differ from the one that built schedtest, so check both forms.
	if jsonOutput(env, c.goTest) {
		if err := checkTestFlags(mode, c, env, true); err != nil {
			return err
		}
	}
	return checkTestFlags(mode, c, env, false)
}

func checkTestFlags(mode string, c config, env map[string]string, stripVerbose bool) error {
	given, stray := testFlags(c.goTest, stripVerbose)
	if isFlag(stray) {
		return usageError("schedtest %s: ambiguous value for %s; use -name=value for custom flags", mode, stray)
	}
	if stray != "" {
		return usageError("schedtest %s: unexpected %q after --; name the package before -- and put arguments for the tests after -args", mode, stray)
	}
	last := map[string]string{}
	for _, f := range given {
		if f.name == "" {
			if err := checkOverrides(mode, c, env, last); err != nil {
				return usageError("%v; use -name=value for custom flags", err)
			}
			continue
		}
		last[f.name] = f.value
	}
	return checkOverrides(mode, c, env, last)
}

func checkOverrides(mode string, c config, env, last map[string]string) error {
	for _, r := range refusals {
		where := "after --"
		value, ok := last[r.name]
		if !ok && !slices.Contains([]string{"run", "bench", "count", "cpuprofile", "o"}, r.name) {
			// runTests passes these itself when the refusal applies.
			where = "in GOFLAGS"
			value, ok = env[r.name]
		}
		if ok && r.when(mode, c, value) {
			return usageError("schedtest %s: -%s %s %s", mode, r.name, where, r.why)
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
	given, _ := parseTestFlags(args)
	for _, f := range given {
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
