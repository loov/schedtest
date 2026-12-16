// Command schedgen generates scheduling tests from Go declarations.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/loov/schedtest/internal/compiler"
)

// main generates a test file or explains which declarations prevent
// generation.
func main() {
	in := flag.String("in", ".", "Go file or package directory")
	out := flag.String("out", "", "generated Go file (default "+compiler.DefaultOutput+" beside the input)")
	explain := flag.Bool("explain", false, "check support and list generation blockers without writing")
	var opts compiler.Options
	flag.BoolVar(&opts.Tests, "tests", true, "include same-package test files")
	flag.StringVar(&opts.State, "state", "", "comma-separated struct names for state encoders")
	flag.StringVar(&opts.Omit, "omit", "", "comma-separated field paths to exclude from -state")
	flag.StringVar(&opts.Native, "native", "", "wrap exported methods starting with sync.Mutex.Lock")
	flag.Parse()
	if *out == "" && !*explain {
		dir := *in
		if info, err := os.Stat(dir); err == nil && !info.IsDir() {
			dir = filepath.Dir(dir)
		}
		*out = filepath.Join(dir, compiler.DefaultOutput)
	}
	if flag.NArg() != 0 || *in == "" || *out != "" && filepath.Clean(*in) == filepath.Clean(*out) {
		flag.Usage()
		os.Exit(2)
	}
	if *explain {
		report, err := opts.Explain(*in, *out)
		fmt.Print(report)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := opts.Generate(*in, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
