// Command schedtest runs Go tests and saves a failing schedule for replay.
//
// The exit status is 0 when the tests pass, 1 when they fail or the
// command cannot run, 2 for a usage error and 3 when replay or minimize
// ran the test but the recorded failure did not occur.
package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/gosource"
)

const usage = `usage: schedtest command [flags] [package or file] [-- go test flags]

Commands:
  explore   run tests and save a failing schedule (package defaults to ".")
  profile   explore one package and print a CPU profile summary
  replay    rerun the schedule saved in a failure file
  minimize  replay a failure file and save a shorter schedule
  explain   list declarations that prevent generated test plans

Run "schedtest command -h" for the flags of a command. Arguments after
"--" go to go test after the package, for example -timeout=1h. They can
include flags of the tests.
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
	filter, bench, out, cpu, native string
	input                           string // failure file to preserve on replay
	compiled, overlay, tests        bool
	overlayExplicit                 bool
	goTest                          []string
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
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "overlay" {
			c.overlayExplicit = true
		}
	})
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
		_, writeErr := fmt.Print(text)
		return errors.Join(err, writeErr)
	case "replay", "minimize":
		if target == "" {
			return usageError("schedtest %s: expected a failure file", mode)
		}
		c.input = target
		replay, err := command.Load(target)
		if err != nil {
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
		if replay.Benchmark {
			c.bench, c.filter = c.filter, "^$"
		}
		return runTests(mode, replay.Package, c, &replay)
	}
	return runTests(mode, cmp.Or(target, "."), c, nil)
}
