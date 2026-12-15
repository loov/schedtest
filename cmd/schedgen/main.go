// Command schedgen generates typed actor frames from a file or package
// of Go declarations. See examples/counter for the supported subset.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/loov/schedtest/internal/compiler"
)

func main() {
	in := flag.String("in", "", "Go file or package directory")
	out := flag.String("out", "", "generated Go file")
	var opts compiler.Options
	flag.BoolVar(&opts.Tests, "tests", false, "include same-package test files")
	flag.StringVar(&opts.State, "state", "", "comma-separated struct names for state encoders")
	flag.StringVar(&opts.Omit, "omit", "", "comma-separated field paths to exclude from -state")
	flag.StringVar(&opts.Native, "native", "", "wrap exported methods starting with sync.Mutex.Lock")
	flag.Parse()
	if *in == "" || *out == "" || filepath.Clean(*in) == filepath.Clean(*out) {
		flag.Usage()
		os.Exit(2)
	}
	if err := opts.Generate(*in, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
