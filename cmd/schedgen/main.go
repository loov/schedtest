// Command schedgen generates scheduling tests from Go declarations.
//
// The exit status is 0 on success, 1 when generation fails or -check finds
// an output that is out of date, and 2 for a usage error.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/gosource"
)

// main generates a test file or explains which declarations prevent
// generation.
func main() {
	gosource.Installed = true
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run parses args, generates, checks or explains, and returns the exit
// status.
func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("schedgen", flag.ContinueOnError)
	flags.SetOutput(stderr)
	in := flags.String("in", ".", "Go file or package directory")
	out := flags.String("out", "", "generated Go file (default "+compiler.DefaultOutput+" beside the input)")
	explain := flags.Bool("explain", false, "check support and list generation blockers without writing")
	verify := flags.Bool("check", false, "fail if the output file differs from what schedgen would write, without writing")
	var opts compiler.Options
	flags.BoolVar(&opts.Tests, "tests", true, "include same-package test files")
	flags.StringVar(&opts.State, "state", "", "comma-separated struct names for state encoders")
	flags.StringVar(&opts.Omit, "omit", "", "comma-separated field paths to exclude from -state")
	flags.StringVar(&opts.Native, "native", "", "receiver type whose exported pointer methods starting with a sync.Mutex Lock get native wrappers")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *out == "" {
		dir := *in
		if compiler.InputFile(dir) {
			dir = filepath.Dir(dir)
		}
		*out = filepath.Join(dir, compiler.DefaultOutput)
	}
	if err := check(flags.Args(), *in, *out); err != nil {
		fmt.Fprintln(stderr, "schedgen:", err)
		flags.Usage()
		return 2
	}
	if *verify && *explain {
		fmt.Fprintln(stderr, "schedgen: -check and -explain cannot be combined")
		flags.Usage()
		return 2
	}
	if *verify {
		// Without flags of its own, -check uses the ones that made the file.
		given := false
		flags.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "in":
				// The directory of the output says nothing new.
				dir, err := filepath.Abs(filepath.Dir(*out))
				path, pathErr := filepath.Abs(*in)
				given = given || err != nil || pathErr != nil || path != dir
			case "tests", "state", "omit", "native":
				given = true
			}
		})
		if made, from, ok := compiler.Recorded(*out); ok && !given {
			opts, *in = made, from
		}
		if err := opts.Check(*in, *out); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	if *explain {
		report, err := opts.Explain(*in, *out)
		_, writeErr := fmt.Fprint(stdout, report)
		if err := errors.Join(err, writeErr); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	if err := opts.Generate(*in, *out); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// check rejects positional arguments and an output that would replace the
// input.
func check(args []string, in, out string) error {
	if len(args) != 0 {
		return fmt.Errorf("unexpected arguments %q; use -in for the input", args)
	}
	if in == "" {
		return errors.New("-in is empty")
	}
	inAbs, err := filepath.Abs(in)
	if err != nil {
		return err
	}
	outAbs, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	if inAbs == outAbs {
		return fmt.Errorf("-out %s would replace the input", out)
	}
	return nil
}
