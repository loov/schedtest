package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/proctree"
)

// errInterrupted is the result of a run that a signal stopped.
var errInterrupted = errors.New("interrupted")

// runTests runs go test on target and saves the failure record. replay is
// the record to reproduce, or nil when exploring.
func runTests(mode, target string, c config, replay *command.Record) error {
	if err := checkRun(mode, target, c); err != nil {
		return err
	}
	ctx, stop := untilStopped()
	defer stop()
	if path, err := goFlagsOverlay(ctx); err != nil {
		return err
	} else if path != "" {
		if c.overlay {
			return usageError("schedtest %s: GOFLAGS sets -overlay, which the generated overlay would replace; add -overlay=false before --", mode)
		}
		// go test takes it from GOFLAGS. As a flag it also reaches go list
		// in other directories and the interpreter.
		c.goTest = append([]string{"-overlay=" + path}, c.goTest...)
	}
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
	}
	argv := []string{"test", "-count=1", "-v", "-run", c.filter}
	binary := filepath.Join(dir, "profile.test")
	if mode == "profile" {
		// An absolute path keeps -outputdir from moving the profile.
		if c.cpu, err = filepath.Abs(c.cpu); err != nil {
			return err
		}
		argv = append(argv, "-cpuprofile", c.cpu, "-o", binary)
	}
	if files.Tests != "" {
		argv = append(argv, "-overlay="+files.Tests)
	}
	argv = append(argv, c.goTest...)
	argv = append(argv, target)
	if replay != nil {
		argv = append(argv, "-args", "-schedtest.replay="+replay.Schedule)
	}
	cmd := exec.CommandContext(ctx, "go", argv...)
	cmd.WaitDelay = 10 * time.Second
	cmd.Env = command.Request{Reports: reports, Minimize: mode == "minimize", Overlay: files.Source, Flags: build.Flags}.Environ(os.Environ())
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	result := proctree.Run(cmd)
	if mode == "profile" && ctx.Err() == nil {
		if err := summarize(ctx, binary, c.cpu); err != nil && result == nil && ctx.Err() == nil {
			return err
		}
	}
	records, lost := collect(build, reports)
	if ctx.Err() != nil {
		// The records are lost with the temporary directory, so finish
		// collecting them. Another signal now ends the process, except a
		// hangup, which both the terminal and its shell send.
		signal.Ignore(syscall.SIGHUP)
		stop()
		build.Context = nil
		records, lost = collect(build, reports)
		result = errInterrupted
	}
	return errors.Join(lost, finish(records, replay, c.out, result, lost != nil))
}

// checkRun rejects arguments that would make a run fail or lose its result.
// A run can take minutes and its record lives in a temporary directory, so
// this includes the output files.
func checkRun(mode, target string, c config) error {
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
		name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		// go test also accepts the names that the test binary uses.
		switch name = strings.TrimPrefix(name, "test."); {
		case name == "args":
			return usageError("schedtest %s: -args after -- would hide the package from go test; pass test binary flags directly", mode)
		case name == "overlay" && c.overlay:
			return usageError("schedtest %s: -overlay after -- would replace the generated overlay; add -overlay=false before --", mode)
		case name == "run" && c.filter != "":
			return usageError("schedtest %s: -run after -- would replace the pattern %s", mode, c.filter)
		case name == "cpuprofile" && mode == "profile":
			return usageError("schedtest profile: -cpuprofile after -- would hide the profile; use -cpu before --")
		}
	}
	if mode == "profile" && strings.Contains(target, "...") {
		return usageError("profiling requires one package")
	}
	if err := fresh(c.out, "-out"); err != nil {
		return err
	}
	return fresh(c.cpu, "-cpu")
}

// goFlagsOverlay returns the -overlay in GOFLAGS.
func goFlagsOverlay(ctx context.Context) (string, error) {
	flags, err := gosource.Build{Context: ctx}.GOFLAGS()
	if ctx.Err() != nil {
		return "", errInterrupted
	}
	path := ""
	for _, flag := range flags {
		if value, ok := strings.CutPrefix(strings.TrimLeft(flag, "-"), "overlay="); ok {
			path = value
		}
	}
	return path, err
}

// untilStopped returns a context that ends with the first signal to stop.
func untilStopped() (context.Context, context.CancelFunc) {
	stopping := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // as under nohup
		stopping = append(stopping, syscall.SIGHUP)
	}
	return signal.NotifyContext(context.Background(), stopping...)
}

// summarize prints the top of a CPU profile. It is an error if go test wrote
// none, as after a failed build or with -c.
func summarize(ctx context.Context, binary, profile string) error {
	if _, err := os.Stat(profile); err != nil {
		return fmt.Errorf("go test wrote no CPU profile: %w", err)
	}
	cmd := exec.CommandContext(ctx, "go", "tool", "pprof", "-top", "-nodecount=12", binary, profile)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// finish prints the failures of a run and saves the one that replay asks
// for, or the first when exploring. result is the error of go test. lost
// tells that records are missing.
func finish(records []command.Record, replay *command.Record, out string, result error, lost bool) error {
	chosen := -1
	for i, f := range records {
		if replay == nil || f.Test == replay.Test && f.Package == replay.Package && (f.Cause == replay.Cause || f.OldCause == replay.Cause) {
			chosen = i
			break
		}
	}
	for i, f := range records {
		if i != chosen {
			// The schedule of the initial state is [], which a shell expands.
			schedule := strings.ReplaceAll(f.Schedule, "[]", "'[]'")
			fmt.Printf("Also failed: %s %s -schedtest.replay=%s\n", f.Package, f.Test, schedule)
		}
	}
	if chosen < 0 {
		// Without any record, a failed go test did not get as far as a
		// schedtest failure, for example because the package does not build.
		if replay != nil && !lost && !errors.Is(result, errInterrupted) && (len(records) > 0 || result == nil) {
			return &exitError{fmt.Errorf("expected failure did not reproduce in %s", replay.Test), statusNotReproduced}
		}
		return result
	}
	f := records[chosen]
	f.OldCause = ""
	if out != "" {
		if err := f.Save(out); err != nil {
			return err
		}
		fmt.Println("Saved", out)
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
// names or on which test finished first. The error holds the records whose
// directory has no package, and collect returns the others with it.
func collect(build gosource.Build, dir string) ([]command.Record, error) {
	reported, err := command.Reported(dir)
	errs := []error{err}
	type listing struct {
		path string
		err  error
	}
	listings := make(map[string]listing)
	var records []command.Record
	for _, f := range reported {
		l, ok := listings[f.Package]
		if !ok {
			pkg, err := build.List(f.Package)
			l = listing{pkg.ImportPath, err}
			listings[f.Package] = l
		}
		if l.err != nil {
			errs = append(errs, f.Lost(l.err))
			continue
		}
		f.Package = l.path
		records = append(records, f)
	}
	slices.SortFunc(records, func(a, b command.Record) int {
		return cmp.Or(cmp.Compare(a.Package, b.Package), cmp.Compare(a.Test, b.Test), cmp.Compare(a.Cause, b.Cause), cmp.Compare(a.Schedule, b.Schedule))
	})
	return records, errors.Join(errs...)
}
