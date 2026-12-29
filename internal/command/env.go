package command

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The schedtest command sets these environment variables for the test
// binaries it runs.
const (
	reportEnv   = "SCHEDTEST_REPORT_DIR"
	profilesEnv = "SCHEDTEST_CPU_DIR"
	legacyEnv   = "SCHEDTEST_LEGACY_CAUSE"
	minimizeEnv = "SCHEDTEST_MINIMIZE"
	overlayEnv  = "SCHEDTEST_OVERLAY"
	flagsEnv    = "SCHEDTEST_BUILDFLAGS"
	linkerEnv   = "SCHEDTEST_LINKER"
)

// Request is what the schedtest command asks of a test binary.
type Request struct {
	// Reports is the directory for the failure records, see Record.Report.
	// It is empty when the binary runs on its own.
	Reports string
	// Profiles is a private directory for CPU profiles from compiled children.
	Profiles string
	// Minimize asks for a shorter reproducer.
	Minimize bool
	// Legacy asks for the original failure signature of an unversioned file.
	Legacy bool
	// Overlay names a go build overlay for the interpreter. It maps the
	// generated files to their real path, so the interpreter can read files
	// that are not on disk.
	Overlay string
	// Flags holds go build flags for the interpreter. The build info of the
	// binary leaves out -modfile and most uses of -mod.
	Flags []string
	// Linker preserves the order of -ldflags, including entries without
	// -X that override a previous assignment.
	Linker []LinkFlag
}

// LinkFlag describes one -ldflags argument. Keep only the names of
// variables set by -X, never their values.
type LinkFlag struct {
	Pattern string
	Local   bool // Pattern is a relative selector resolved against the command directory.
	Names   []string
}

// Current is the request this process started with. It is out of the
// environment by the time tests run, so a go test that a test starts does
// not report its failures to this run or load its source with these flags.
// Tests can assign another request.
var Current = take()

// Marker distinguishes the test binaries run by this request from nested
// go test commands that inherit the environment. Even packages that do not
// import schedtest must accept the flag. Go forwards repeated -run flags in
// order to test binaries and their fuzz workers. Pass this one before the
// actual filter so only the latter selects tests.
func (r Request) Marker() string {
	return "-test.run=" + filepath.Base(filepath.Dir(r.Reports))
}

// Environ returns env with r for the test binaries.
func (r Request) Environ(env []string) []string {
	minimize := ""
	if r.Minimize {
		minimize = "1"
	}
	legacy := ""
	if r.Legacy {
		legacy = "1"
	}
	// Keep the original format for ordinary flags, since the test binary
	// may use an older version of the package.
	flags := slices.Clone(r.Flags)
	for i, arg := range flags {
		if strings.Contains(arg, "\n") || strings.HasPrefix(arg, `"`) {
			flags[i] = strconv.Quote(arg)
		}
	}
	var linker []byte
	if len(r.Linker) != 0 {
		linker, _ = json.Marshal(r.Linker) // strings always encode
	}
	return append(slices.Clone(env),
		legacyEnv+"="+legacy, reportEnv+"="+r.Reports, profilesEnv+"="+r.Profiles,
		minimizeEnv+"="+minimize, overlayEnv+"="+r.Overlay,
		flagsEnv+"="+strings.Join(flags, "\n"), linkerEnv+"="+string(linker))
}

// take reads the request and removes it from the environment. A fuzzing
// binary keeps it, since it runs its inputs in copies of itself that need the
// same request.
func take() Request {
	r := Request{
		Legacy:   os.Getenv(legacyEnv) == "1",
		Reports:  os.Getenv(reportEnv),
		Profiles: os.Getenv(profilesEnv),
		Minimize: os.Getenv(minimizeEnv) == "1",
		Overlay:  os.Getenv(overlayEnv),
	}
	if flags := os.Getenv(flagsEnv); flags != "" {
		r.Flags = strings.Split(flags, "\n")
		for i, arg := range r.Flags {
			if strings.HasPrefix(arg, `"`) {
				if value, err := strconv.Unquote(arg); err == nil {
					r.Flags[i] = value
				}
			}
		}
	}
	if data := os.Getenv(linkerEnv); data != "" {
		if err := json.Unmarshal([]byte(data), &r.Linker); err != nil {
			r.Linker = nil
		}
	}
	if r.Reports == "" || !slices.Contains(os.Args[1:], r.Marker()) {
		r = Request{}
	} else if fuzzing(os.Args[1:]) {
		return r
	}
	for _, name := range []string{reportEnv, profilesEnv, legacyEnv, minimizeEnv, overlayEnv, flagsEnv, linkerEnv} {
		os.Unsetenv(name)
	}
	return r
}

// TestFlags lists go test flags that the command forwards to the test
// binary as -test.name. The value tells whether the flag takes an argument.
var TestFlags = func() map[string]bool {
	flags := map[string]bool{}
	for _, name := range strings.Fields("artifacts benchmem failfast fullpath short v") {
		flags[name] = false
	}
	for _, name := range strings.Fields(`bench benchtime blockprofile blockprofilerate count coverprofile cpu cpuprofile
fuzz fuzzminimizetime fuzztime list memprofile memprofilerate mutexprofile mutexprofilefraction outputdir
parallel run shuffle skip timeout trace`) {
		flags[name] = true
	}
	return flags
}()

// fuzzing reports whether args ask the test binary to fuzz.
func fuzzing(args []string) bool {
	pattern := ""
	for i := 0; i < len(args); i++ {
		arg, ok := strings.CutPrefix(args[i], "-")
		if !ok || arg == "" || arg == "-" {
			break
		}
		name, value, joined := strings.Cut(strings.TrimPrefix(arg, "-"), "=")
		short, binary := strings.CutPrefix(name, "test.")
		takesValue, known := TestFlags[short]
		if !joined && i+1 < len(args) {
			if !binary || !known {
				// As in parseTestFlags, a custom flag may take a separate value.
				next := args[i+1]
				takesValue = next == "-" || !strings.HasPrefix(next, "-")
			}
			if takesValue {
				i++
				value = args[i]
			}
		}
		if binary && short == "fuzz" {
			pattern = value
		}
	}
	return pattern != ""
}
