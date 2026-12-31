package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/compiler/native"
	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/proctree"
)

// errInterrupted is the result of a run that a signal stopped.
var errInterrupted = errors.New("interrupted")

// runTests runs go test on target and saves the failure record. replay is
// the record to reproduce, or nil when exploring.
func runTests(mode, target string, c config, replay *command.Record) error {
	ctx, kill, stop := untilStopped()
	defer stop()
	env, linker, err := goFlags(ctx, c.goTest)
	if err != nil {
		return err
	}
	if err := checkRun(mode, target, c, env); err != nil {
		return err
	}
	json := jsonOutput(env, c.goTest)
	messages := os.Stdout
	if json {
		messages = os.Stderr // leave stdout to go test's JSON event stream
	}
	// The test binary runs in the package directory. Pass GOFLAGS
	// paths through buildFlags before following explicit overrides.
	for _, name := range []string{"overlay", "modfile", "pkgdir"} {
		if path := env[name]; path != "" {
			c.goTest = append([]string{"-" + name + "=" + path}, c.goTest...)
		}
	}
	// A test binary runs in its package directory. Resolve a relative
	// TMPDIR here before passing paths to it.
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(tmp, "schedtest-*")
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
	if err := checkGoOutputs(build, mode, target, c, env); err != nil {
		return err
	}
	if _, err := build.OverlayFiles(); err != nil {
		return err
	}
	// A recovery record printed when collect could not list the
	// package still holds the test directory. Match by import path
	// just as collect does when listing succeeds.
	if replay != nil && filepath.IsAbs(replay.Package) {
		pkg, err := build.List(replay.Package)
		if err != nil {
			return err
		}
		replay.Package = pkg.ImportPath
	}
	var nativeOverlay string
	if c.overlay {
		nativeOverlay, err = native.Overlay(build, target, overlay)
		if ctx.Err() != nil {
			return errInterrupted
		}
		if err != nil {
			return err
		}
	}
	req := command.Request{
		Reports: reports, Minimize: mode == "minimize",
		Overlay: nativeOverlay, Flags: build.Flags, Linker: linker,
	}
	// The marker is a -run flag too, so that go test ignores the pattern in
	// GOFLAGS. Pass it on when this command has none.
	pattern := env["run"]
	if c.filter != nil {
		pattern = *c.filter
	}
	argv := []string{"test", "-count=1"}
	if !json {
		// In JSON mode go test injects -test.v=test2json. A later -v
		// would remove the markers that distinguish events from text.
		argv = append(argv, "-v")
	}
	argv = append(argv, req.Marker(), "-run", pattern)
	if replay != nil {
		argv = append(argv, "-bench", c.bench)
	}
	binary := filepath.Join(dir, "profile.test")
	profile := filepath.Join(dir, "cpu.out")
	if mode == "profile" {
		req.Profiles = filepath.Join(dir, "profiles")
		if err := os.Mkdir(req.Profiles, 0700); err != nil {
			return err
		}
		// go test truncates an existing file. Give it a private path.
		argv = append(argv, "-cpuprofile", profile, "-o", binary)
	}
	if nativeOverlay != "" {
		c.goTest = withOverlay(c.goTest, nativeOverlay)
	}
	// A flag that go test does not know ends the list of packages, and an
	// argument for the tests ends the flags.
	argv = append(argv, target)
	if replay != nil {
		// Keep the scheduling metadata with the choices even for
		// schedules short enough to fit on the command line.
		path := filepath.Join(dir, "replay.json")
		if err := replay.Save(path); err != nil {
			return err
		}
		argv = append(argv, "-schedtest.replay-file="+path)
	}
	argv = append(argv, c.goTest...)
	cmd := exec.CommandContext(ctx, "go", argv...)
	cmd.WaitDelay = 10 * time.Second
	cmd.Env = req.Environ(os.Environ())
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	result := proctree.RunKill(cmd, kill)
	var profileErr error
	if mode == "profile" && ctx.Err() == nil {
		// An abrupt exit can leave an empty or truncated file. Let
		// pprof read it before reserving the destination.
		merged, err := mergeProfiles(ctx, kill, req.Profiles, profile)
		profileErr = err
		if merged != profile {
			binary, profile = "", merged
		}
		if profileErr == nil {
			profileErr = summarize(ctx, kill, messages, binary, profile)
		}
		if ctx.Err() != nil {
			profileErr = nil // report the interruption below
		} else if profileErr == nil {
			profileErr = saveProfile(profile, c.cpu)
		}
	}
	var records []command.Record
	var lost error
	if ctx.Err() == nil {
		records, lost = collect(build, reports)
	}
	if ctx.Err() != nil {
		// The records are lost with the temporary directory, so finish
		// collecting them. Another signal now ends the process, except a
		// hangup, which both the terminal and its shell send, and a repeat
		// of the signal that led here.
		signal.Ignore(syscall.SIGHUP)
		time.AfterFunc(sameRequest, stop)
		build.Context = nil
		records, lost = collect(build, reports)
		result = errInterrupted
	}
	return errors.Join(profileErr, lost, finish(messages, records, replay, c.out, result, lost != nil))
}

// checkRun rejects arguments that would make a run fail or lose its result.
// env holds the flags in GOFLAGS.
// A run can take minutes and its record lives in a temporary directory, so
// this includes the output files.
func checkRun(mode, target string, c config, env map[string]string) error {
	if strings.HasPrefix(target, "-") {
		return usageError("invalid package %q", target)
	}
	if err := checkFlags(mode, c, env); err != nil {
		return err
	}
	if mode == "profile" && strings.Contains(target, "...") {
		return usageError("profiling requires one package")
	}
	if mode == "profile" {
		if c.cpu == "" {
			return usageError("-cpu needs a file name")
		}
		if c.out != "" {
			same, err := sameOutput(c.cpu, c.out)
			if err != nil {
				return err
			}
			if same {
				return usageError("-cpu and -out must name different files")
			}
		}
	}
	if err := fresh(c.out, "-out"); err != nil {
		return err
	}
	return fresh(c.cpu, "-cpu")
}

// outputTarget follows final symlinks even when their target has yet
// to be created. Stat on the parent handles links within the directory.
func outputTarget(name string) (string, error) {
	for range 40 {
		info, err := os.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			return name, nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			return name, nil
		}
		target, err := os.Readlink(name)
		if err != nil {
			return "", err
		}
		dir, _ := filepath.Split(name)
		if !filepath.IsAbs(target) {
			target = dir + target
		}
		name = target
	}
	return "", fmt.Errorf("too many symbolic links resolving %s", name)
}

// sameOutput also handles aliases of an existing replay file. For names that
// differ only in case, ask the destination filesystem how it folds them.
func sameOutput(a, b string) (bool, error) {
	if left, err := os.Stat(a); err == nil {
		if right, err := os.Stat(b); err == nil {
			return os.SameFile(left, right), nil
		}
	}
	a, err := outputTarget(a)
	if err != nil {
		return false, err
	}
	b, err = outputTarget(b)
	if err != nil {
		return false, err
	}
	dir, x := filepath.Split(a)
	other, y := filepath.Split(b)
	if !strings.EqualFold(x, y) {
		return false, nil
	}
	if a == b {
		return true, nil
	}
	if dir == "" {
		dir = "."
	}
	if other == "" {
		other = "."
	}
	first, err := os.Stat(dir)
	if err != nil {
		return false, err
	}
	second, err := os.Stat(other)
	if err != nil || !os.SameFile(first, second) {
		return false, err
	}
	if x == y {
		return true, nil
	}
	probe, err := os.MkdirTemp(dir, ".schedtest-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(probe)
	if err := os.Mkdir(profilePath(probe, x), 0700); err != nil {
		return false, err
	}
	defer os.Remove(profilePath(probe, x))
	_, err = os.Stat(profilePath(probe, y))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// sameRequest is the time after a signal in which another one counts as a
// repeat of it. timeout signals its child and then its whole group, and a
// wrapper can pass on the interrupt that the terminal sent to both.
const sameRequest = 250 * time.Millisecond

// untilStopped returns a context that ends with the first signal to stop,
// and a channel that closes with the second. A hangup is never the second,
// since both the terminal and its shell send one. After stop, a signal has
// its default effect again.
func untilStopped() (ctx context.Context, kill <-chan struct{}, stop func()) {
	stopping := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // as under nohup
		stopping = append(stopping, syscall.SIGHUP)
	}
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, stopping...)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	second := make(chan struct{})
	go func() {
		var first time.Time
		for {
			select {
			case sig := <-signals:
				switch {
				case first.IsZero():
					first = time.Now()
					cancel()
				case sig != syscall.SIGHUP && time.Since(first) > sameRequest:
					close(second)
					return
				}
			case <-stopped:
				return
			}
		}
	}()
	return ctx, second, sync.OnceFunc(func() {
		signal.Stop(signals)
		close(stopped)
		cancel()
	})
}

// saveProfile creates the destination only if it is still free.
//
//nolint:forbidigo // Profiles are binary output outside the source overlay.
func saveProfile(profile, path string) error {
	src, err := os.Open(profile)
	if err != nil {
		return fmt.Errorf("go test wrote no CPU profile: %w", err)
	}
	defer src.Close()
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if err = errors.Join(err, dst.Close()); err != nil {
		os.Remove(path)
	}
	return err
}

// mergeProfiles combines the host with all Run and RunBenchmark
// children. Go profiles carry symbols for their own executables. Using
// the host binary to resolve addresses from a child can mislabel samples.
func mergeProfiles(ctx context.Context, kill <-chan struct{}, dir, host string) (string, error) {
	entries, err := os.ReadDir(dir) //nolint:forbidigo // Private profile directory, outside the source overlay.
	if err != nil || len(entries) == 0 {
		return host, err
	}
	args := []string{"tool", "pprof", "-proto", "-symbolize=none", host}
	for _, e := range entries {
		args = append(args, filepath.Join(dir, e.Name()))
	}
	out, err := os.CreateTemp(dir, "merged-*.cpu")
	if err != nil {
		return "", err
	}
	var warnings bytes.Buffer
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Stdout, cmd.Stderr = out, &warnings
	cmd.WaitDelay = 10 * time.Second
	err = errors.Join(proctree.RunKill(cmd, kill), out.Close())
	// pprof can exit successfully after discarding a truncated input.
	// In binary output mode diagnostics are the only sign of a partial
	// merge. Never publish that result as a complete profile.
	if warnings.Len() != 0 {
		err = errors.Join(err, errors.New(strings.TrimSpace(warnings.String())))
	}
	if err != nil {
		return "", fmt.Errorf("merging CPU profiles: %w", err)
	}
	return out.Name(), nil
}

// summarize prints the top of a CPU profile.
func summarize(ctx context.Context, kill <-chan struct{}, messages io.Writer, binary, profile string) error {
	args := []string{"tool", "pprof", "-top", "-nodecount=12"}
	if binary != "" {
		args = append(args, binary)
	} else {
		args = append(args, "-symbolize=none")
	}
	cmd := exec.CommandContext(ctx, "go", append(args, profile)...)
	cmd.WaitDelay = 10 * time.Second
	cmd.Stdout = messages
	cmd.Stderr = os.Stderr
	return proctree.RunKill(cmd, kill)
}

// reproduces compares the requested schedule before minimization.
func reproduces(f, want command.Record) bool {
	return f.Test == want.Test && f.Package == want.Package &&
		f.Scheduling == want.Scheduling &&
		cmp.Or(f.Requested, f.Schedule) == want.Schedule &&
		f.PanicType == want.PanicType && f.PanicOrigin == want.PanicOrigin && f.Cause == want.Cause
}

// finish prints the failures of a run and saves the one that replay asks
// for, or the first when exploring. result is the error of go test. lost
// tells that records are missing.
func finish(messages io.Writer, records []command.Record, replay *command.Record, out string, result error, lost bool) (err error) {
	// Keep saving the primary record even if the summary cannot be
	// written. Flush reports the first write error too.
	w := bufio.NewWriter(messages)
	defer func() { err = errors.Join(err, w.Flush()) }()
	chosen := -1
	for i, f := range records {
		if replay == nil || reproduces(f, *replay) {
			chosen = i
			break
		}
	}
	// A full buffer can raise SIGPIPE on stdout before Write returns.
	// Keep the primary failure before printing even the first summary.
	var f command.Record
	saved := false
	if chosen >= 0 {
		f = records[chosen]
		f.Requested = ""
		if out != "" {
			saveErr := f.Save(out)
			saved = saveErr == nil
			defer func() { err = errors.Join(saveErr, err) }()
		}
	}
	for i, f := range records {
		if i != chosen {
			// The schedule of the initial state is [], which a shell expands.
			schedule := strings.ReplaceAll(f.Schedule, "[]", "'[]'")
			fmt.Fprintf(w, "Also failed: %s %s -schedtest.replay=%s\n", f.Package, f.Test, schedule)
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
	if saved {
		fmt.Fprintln(w, "Saved", out)
	}
	if replay != nil {
		fmt.Fprintln(w, "Reproduced", f.Test, f.Schedule)
	}
	// TestMain or an execution wrapper can mask a failing exit status.
	if result == nil {
		return fmt.Errorf("%s failed despite a successful go test exit", f.Test)
	}
	return result
}

// fresh accepts an empty path or a new file in an existing directory.
func fresh(path, flagName string) error {
	if path == "" {
		return nil
	}
	_, err := os.Lstat(path)
	switch {
	case err == nil:
		return fmt.Errorf("%s exists; choose a new path with %s", path, flagName)
	case errors.Is(err, fs.ErrNotExist):
		dir, file := filepath.Split(path)
		if file == "" {
			return fmt.Errorf("%s needs a file name", flagName)
		}
		if dir == "" {
			return nil
		}
		_, err = os.Stat(dir)
		return err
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
		return cmp.Or(
			cmp.Compare(a.Package, b.Package),
			cmp.Compare(a.Test, b.Test),
			cmp.Compare(a.Cause, b.Cause),
			cmp.Compare(a.PanicType, b.PanicType),
			cmp.Compare(a.PanicOrigin, b.PanicOrigin),
			cmp.Compare(a.Schedule, b.Schedule),
			cmp.Compare(a.Scheduling, b.Scheduling),
		)
	})
	return records, errors.Join(errs...)
}
