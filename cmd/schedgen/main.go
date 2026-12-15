// Command schedgen generates typed actor frames from a self-contained
// file of Go declarations. See examples/counter for the supported subset.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/loov/schedtest/internal/compiler"
)

func main() {
	in := flag.String("in", "", "self-contained Go source")
	out := flag.String("out", "", "generated Go file")
	var opts compiler.Options
	flag.StringVar(&opts.State, "state", "", "generate an encoder for an existing struct")
	flag.StringVar(&opts.Omit, "omit", "", "comma-separated field paths to exclude from -state")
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
