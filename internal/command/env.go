package command

// The schedtest command sets these environment variables for the test
// binaries it runs.
const (
	// ReportEnv names the directory for the failure records, see
	// Record.Report. A test binary without it runs on its own.
	ReportEnv = "SCHEDTEST_REPORT_DIR"
	// MinimizeEnv is 1 to ask for a shorter reproducer.
	MinimizeEnv = "SCHEDTEST_MINIMIZE"
	// OverlayEnv names a go build overlay for the interpreter. It maps the
	// generated files to their real path, so the interpreter can read files
	// that are not on disk.
	OverlayEnv = "SCHEDTEST_OVERLAY"
	// FlagsEnv holds go build flags for the interpreter, one per line. The
	// build info of the binary leaves out -modfile and most uses of -mod.
	FlagsEnv = "SCHEDTEST_BUILDFLAGS"
)
