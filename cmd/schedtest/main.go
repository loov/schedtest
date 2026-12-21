// Command schedtest runs Go tests and saves a failing schedule for replay.
//
// The exit status is 0 when the tests pass, 1 when they fail or the
// command cannot run, 2 for a usage error and 3 when replay or minimize
// ran the test but the recorded failure did not occur.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/proctree"
)

const usage = `usage: schedtest command [flags] [package or file] [-- go test flags]

Commands:
  explore   run tests and save a failing schedule (package defaults to ".")
  profile   explore one package and print a CPU profile summary
  replay    rerun the schedule saved in a failure file
  minimize  replay a failure file and save a shorter schedule
  explain   list declarations that prevent generated test plans

Run "schedtest command -h" for the flags of a command. Arguments after
"--" go to go test before the package, for example -timeout=1h.
`

// statusNotReproduced is the exit status when replay or minimize ran the
// test and the recorded failure did not occur.
const statusNotReproduced = 3

// exitError carries an exit status other than 1. A nil err means the
// message has already been printed.
type exitError struct {
	err  error
	code int
}

// Error returns the message, or the status when the message was printed.
func (e *exitError) Error() string {
	if e.err == nil {
		return fmt.Sprintf("exit status %d", e.code)
	}
	return e.err.Error()
}

// Unwrap returns the underlying error.
func (e *exitError) Unwrap() error { return e.err }

// usageError reports a command line mistake with exit status 2.
func usageError(format string, args ...any) error {
	return &exitError{fmt.Errorf(format, args...), 2}
}

// main prints a command failure to standard error and exits with its status.
func main() {
	gosource.Installed = true
	err := run(os.Args[1:])
	if e, ok := errors.AsType[*exitError](err); err != nil && !(ok && e.err == nil) {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(exitCode(err))
}

// exitCode maps a run error to the process exit status.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if e, ok := errors.AsType[*exitError](err); ok {
		return e.code
	}
	return 1
}

// config holds the flags of one command. Each command registers only the
// flags it uses, so the others fail to parse instead of being ignored.
type config struct {
	filter, out, cpu, native string
	compiled, overlay, tests bool
	goTest                   []string
}

// run dispatches the selected command using a package pattern or saved failure
// file.
func run(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return &exitError{code: 2}
	}
	mode := args[0]
	switch mode {
	case "-h", "-help", "--help", "help":
		fmt.Fprint(os.Stderr, usage)
		return &exitError{code: 0}
	case "explore", "profile", "replay", "minimize", "explain":
	default:
		fmt.Fprint(os.Stderr, usage)
		return usageError("unknown command %q", mode)
	}
	rest := args[1:]
	var c config
	if i := slices.Index(rest, "--"); i >= 0 {
		rest, c.goTest = rest[:i], rest[i+1:]
	}
	operand := "package"
	if mode == "replay" || mode == "minimize" {
		operand = "file"
	}
	flags := flag.NewFlagSet("schedtest "+mode, flag.ContinueOnError)
	flags.Usage = func() {
		w := flags.Output()
		switch mode {
		case "explain":
			fmt.Fprintln(w, "usage: schedtest explain [flags] [package]")
		case "replay", "minimize":
			fmt.Fprintf(w, "usage: schedtest %s [flags] file [-- go test flags]\n", mode)
		default:
			fmt.Fprintf(w, "usage: schedtest %s [flags] [package] [-- go test flags]\n", mode)
		}
		flags.PrintDefaults()
	}
	if mode == "explain" {
		flags.StringVar(&c.native, "native", "", "explain the exported methods of this receiver type as native wrappers")
		flags.BoolVar(&c.tests, "tests", true, "include same-package test files")
	} else {
		if mode == "explore" || mode == "profile" {
			flags.StringVar(&c.filter, "run", "", "Go test name pattern")
		}
		out, help := "failure.json", "new file for the failure record"
		switch mode {
		case "replay":
			out, help = "", "new file for the reproduced failure record"
		case "minimize":
			out = "minimized.json"
		}
		flags.StringVar(&c.out, "out", out, help)
		if mode == "profile" {
			flags.StringVar(&c.cpu, "cpu", "cpu.out", "new file for the CPU profile")
		}
		flags.BoolVar(&c.compiled, "compiled", false, "compile register operations and loops of the model in the test overlay")
		flags.BoolVar(&c.overlay, "overlay", true, "generate test plans in a temporary build overlay")
	}
	if err := flags.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return &exitError{code: 0}
		}
		return &exitError{code: 2}
	}
	if flags.NArg() > 1 {
		return usageError("schedtest %s: expected one %s, got %q", mode, operand, flags.Args())
	}
	target := flags.Arg(0)
	switch mode {
	case "explain":
		if c.goTest != nil {
			return usageError("schedtest explain does not run go test")
		}
		dir := cmp.Or(target, ".")
		if strings.Contains(dir, "...") {
			return usageError("schedtest explain takes one package, not the pattern %q", dir)
		}
		// The compiler reads a directory or file, so resolve an import path.
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) && !strings.HasPrefix(dir, ".") && !filepath.IsAbs(dir) {
			pkg, err := gosource.Resolve(".", dir)
			if err != nil {
				return err
			}
			dir = pkg.Dir
		}
		text, err := (compiler.Options{Native: c.native, Tests: c.tests}).Explain(dir, "")
		fmt.Print(text)
		return err
	case "replay", "minimize":
		if target == "" {
			return usageError("schedtest %s: expected a failure file", mode)
		}
		var replay command.Record
		if err := read(target, &replay); err != nil {
			return err
		}
		if replay.Package == "" || replay.Test == "" || replay.Schedule == "" || replay.Cause == "" {
			return errors.New("incomplete failure file")
		}
		names := strings.Split(replay.Test, "/")
		for i, n := range names {
			names[i] = "^" + regexp.QuoteMeta(n) + "$"
		}
		c.filter = strings.Join(names, "/")
		return runTests(mode, replay.Package, c, &replay)
	}
	return runTests(mode, cmp.Or(target, "."), c, nil)
}

var errInterrupted = errors.New("interrupted")

// runTests runs go test on target and saves the failure record. replay is
// the record to reproduce, or nil when exploring.
func runTests(mode, target string, c config, replay *command.Record) error {
	if strings.HasPrefix(target, "-") {
		return usageError("invalid package %q", target)
	}
	if c.compiled && !c.overlay {
		return usageError("-compiled requires -overlay")
	}
	for _, arg := range c.goTest {
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		switch name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "="); {
		case name == "args":
			return usageError("schedtest %s: -args after -- would hide the package from go test; pass test binary flags directly", mode)
		case name == "overlay" && c.overlay:
			return usageError("schedtest %s: -overlay after -- would replace the generated overlay; add -overlay=false before --", mode)
		}
	}
	if mode == "profile" && strings.Contains(target, "...") {
		return usageError("profiling requires one package")
	}
	// Check the outputs first. A run can take minutes and its record lives
	// in a temporary directory.
	if err := fresh(c.out, "-out"); err != nil {
		return err
	}
	if err := fresh(c.cpu, "-cpu"); err != nil {
		return err
	}
	stopping := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // as under nohup
		stopping = append(stopping, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), stopping...)
	defer stop()
	dir, err := os.MkdirTemp("", "schedtest-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	reports, overlay := filepath.Join(dir, "reports"), filepath.Join(dir, "overlay")
	for _, d := range []string{reports, overlay} {
		if err := os.Mkdir(d, 0700); err != nil {
			return err
		}
	}
	argv := []string{"test", "-count=1", "-v", "-run", c.filter}
	binary := filepath.Join(dir, "profile.test")
	if mode == "profile" {
		argv = append(argv, "-cpuprofile", c.cpu, "-o", binary)
	}
	build := gosource.Build{Context: ctx, Flags: buildFlags(c.goTest)}
	var files compiler.Overlay
	if c.overlay {
		files, err = compiler.TestOverlay(build, target, overlay, c.compiled)
		if ctx.Err() != nil {
			return errInterrupted
		}
		if err != nil {
			return err
		}
		if c.compiled {
			fmt.Fprintf(os.Stderr, "schedtest: compiled %d register blocks\n", files.Blocks)
		}
		if files.Tests != "" {
			argv = append(argv, "-overlay="+files.Tests)
		}
	}
	argv = append(argv, c.goTest...)
	argv = append(argv, target)
	if replay != nil {
		argv = append(argv, "-args", "-schedtest.replay="+replay.Schedule)
	}
	cmd := exec.CommandContext(ctx, "go", argv...)
	cmd.WaitDelay = 10 * time.Second
	cmd.Env = append(os.Environ(), "SCHEDTEST_REPORT_DIR="+reports, "SCHEDTEST_MINIMIZE=0", gosource.OverlayEnv+"="+files.Source,
		gosource.FlagsEnv+"="+strings.Join(build.Flags, "\n"))
	if mode == "minimize" {
		cmd.Env = append(cmd.Env, "SCHEDTEST_MINIMIZE=1")
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	result := proctree.Run(cmd)
	if mode == "profile" && ctx.Err() == nil {
		// A failed build writes no profile to summarize.
		if _, err := os.Stat(c.cpu); err == nil {
			summary := exec.CommandContext(ctx, "go", "tool", "pprof", "-top", "-nodecount=12", binary, c.cpu)
			summary.Stdout = os.Stdout
			summary.Stderr = os.Stderr
			if err := summary.Run(); err != nil && result == nil && ctx.Err() == nil {
				return err
			}
		}
	}
	records, err := collect(build, reports)
	interrupted := ctx.Err() != nil
	if interrupted {
		// The records are lost with the temporary directory, so finish
		// collecting them. Another signal now ends the process, except a
		// hangup, which both the terminal and its shell send.
		signal.Ignore(syscall.SIGHUP)
		stop()
		build.Context = nil
		records, err = collect(build, reports)
		result = errInterrupted
	}
	if err != nil {
		return err
	}
	chosen := -1
	for i, f := range records {
		if replay == nil || f.Test == replay.Test && f.Package == replay.Package && (f.Cause == replay.Cause || f.OldCause == replay.Cause) {
			chosen = i
			break
		}
	}
	for i, f := range records {
		if i != chosen {
			fmt.Printf("Also failed: %s %s -schedtest.replay=%s\n", f.Package, f.Test, f.Schedule)
		}
	}
	if chosen < 0 {
		// Without any record, a failed go test did not get as far as a
		// schedtest failure, for example because the package does not build.
		if replay != nil && !interrupted && (len(records) > 0 || result == nil) {
			return &exitError{fmt.Errorf("expected failure did not reproduce in %s", replay.Test), statusNotReproduced}
		}
		return result
	}
	f := records[chosen]
	f.OldCause = ""
	if c.out != "" {
		if err := save(c.out, f); err != nil {
			return err
		}
		fmt.Println("Saved", c.out)
	}
	if replay != nil {
		fmt.Println("Reproduced", f.Test, f.Schedule)
	}
	return result
}

// packageFlags names the go test flags that change which files or export
// data belong to a package. The value tells whether the flag needs one.
var packageFlags = map[string]bool{
	"tags": true, "mod": true, "modfile": true, "overlay": true, "compiler": true, "installsuffix": true, "pkgdir": true,
	"race": false, "msan": false, "asan": false,
}

// buildFlags picks the flags for go list from the arguments for go test, so
// both see the same files. go list also runs in other directories, so file
// names become absolute.
func buildFlags(args []string) []string {
	var flags []string
	for i := 0; i < len(args); i++ {
		name, ok := strings.CutPrefix(args[i], "-")
		name, value, joined := strings.Cut(strings.TrimPrefix(name, "-"), "=")
		takesValue, known := packageFlags[name]
		if !ok || !known {
			continue
		}
		if !takesValue {
			flags = append(flags, args[i])
			continue
		}
		if !joined && i+1 < len(args) {
			i++
			value = args[i]
		}
		if value != "" && (name == "modfile" || name == "overlay" || name == "pkgdir") {
			if path, err := filepath.Abs(value); err == nil {
				value = path
			}
		}
		flags = append(flags, "-"+name+"="+value)
	}
	return flags
}

// fresh reports an error unless path is empty or names no file yet.
func fresh(path, flagName string) error {
	if path == "" {
		return nil
	}
	_, err := os.Lstat(path)
	switch {
	case err == nil:
		return fmt.Errorf("%s exists; choose a new path with %s", path, flagName)
	case errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return err
	}
}

// collect reads the failure records that test binaries wrote to dir,
// replaces each test directory with its import path and sorts the records
// by package, test and cause, so the saved one does not depend on file
// names or on which test finished first.
func collect(build gosource.Build, dir string) ([]command.Record, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	paths := make(map[string]string)
	var records []command.Record
	for _, file := range files {
		// An interrupted test can leave a record it did not write yet.
		if info, err := file.Info(); err == nil && info.Size() == 0 {
			continue
		}
		var f command.Record
		if err := read(filepath.Join(dir, file.Name()), &f); err != nil {
			return nil, err
		}
		path, ok := paths[f.Package]
		if !ok {
			pkg, err := build.List(f.Package)
			if err != nil {
				return nil, err
			}
			path = pkg.ImportPath
			paths[f.Package] = path
		}
		f.Package = path
		records = append(records, f)
	}
	slices.SortFunc(records, func(a, b command.Record) int {
		return cmp.Or(cmp.Compare(a.Package, b.Package), cmp.Compare(a.Test, b.Test), cmp.Compare(a.Cause, b.Cause), cmp.Compare(a.Schedule, b.Schedule))
	})
	return records, nil
}

// save writes f to a new file at path. If that fails, the error includes the
// record, which would otherwise be lost with the temporary directory.
func save(path string, f command.Record) error {
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		_, err = dst.Write(data)
		if closeErr := dst.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		return fmt.Errorf("%w\nfailure record:\n%s", err, data)
	}
	return nil
}

// read loads a failure report and translates cause names from older scheduler
// packages.
func read(path string, f *command.Record) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	// Older reports recorded the package that originally defined these errors.
	switch kind, _, _ := strings.Cut(f.Cause, " "); kind {
	case "scheduler.Violation", "scheduler.Deadlock", "scheduler.Fault":
		f.Cause = "schedtest." + strings.TrimPrefix(f.Cause, "scheduler.")
	}
	return nil
}
