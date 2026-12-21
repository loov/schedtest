package command

import (
	"os"
	"slices"
	"strings"
)

// The schedtest command sets these environment variables for the test
// binaries it runs.
const (
	reportEnv   = "SCHEDTEST_REPORT_DIR"
	minimizeEnv = "SCHEDTEST_MINIMIZE"
	overlayEnv  = "SCHEDTEST_OVERLAY"
	flagsEnv    = "SCHEDTEST_BUILDFLAGS"
)

// Request is what the schedtest command asks of a test binary.
type Request struct {
	// Reports is the directory for the failure records, see Record.Report.
	// It is empty when the binary runs on its own.
	Reports string
	// Minimize asks for a shorter reproducer.
	Minimize bool
	// Overlay names a go build overlay for the interpreter. It maps the
	// generated files to their real path, so the interpreter can read files
	// that are not on disk.
	Overlay string
	// Flags holds go build flags for the interpreter. The build info of the
	// binary leaves out -modfile and most uses of -mod.
	Flags []string
}

// Current is the request this process started with. It is out of the
// environment by the time tests run, so a go test that a test starts does
// not report its failures to this run or load its source with these flags.
// Tests can assign another request.
var Current = take()

// Environ returns env with r for the test binaries.
func (r Request) Environ(env []string) []string {
	minimize := ""
	if r.Minimize {
		minimize = "1"
	}
	return append(slices.Clone(env), reportEnv+"="+r.Reports, minimizeEnv+"="+minimize, overlayEnv+"="+r.Overlay, flagsEnv+"="+strings.Join(r.Flags, "\n"))
}

// take reads the request and removes it from the environment. A fuzzing
// binary keeps it, since it runs its inputs in copies of itself that need the
// same request.
func take() Request {
	r := Request{Reports: os.Getenv(reportEnv), Minimize: os.Getenv(minimizeEnv) == "1", Overlay: os.Getenv(overlayEnv)}
	if flags := os.Getenv(flagsEnv); flags != "" {
		r.Flags = strings.Split(flags, "\n")
	}
	if fuzzing(os.Args[1:]) {
		return r
	}
	for _, name := range []string{reportEnv, minimizeEnv, overlayEnv, flagsEnv} {
		os.Unsetenv(name)
	}
	return r
}

// fuzzing reports whether args ask the test binary to fuzz.
func fuzzing(args []string) bool {
	pattern := ""
	for i, arg := range args {
		name, value, joined := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if name != "test.fuzz" {
			continue
		}
		if !joined && i+1 < len(args) {
			value = args[i+1]
		}
		pattern = value // the last use counts
	}
	return pattern != ""
}
