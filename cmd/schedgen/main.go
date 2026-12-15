// Command schedgen generates typed actor frames from a self-contained
// file of Go declarations. See examples/counter for the supported subset.
package main

import (
	"flag"
	"fmt"
	"github.com/loov/schedtest/internal/compiler"
	"os"
	"path/filepath"
)

func main() {
	in := flag.String("in", "", "self-contained Go source")
	out := flag.String("out", "", "generated Go file")
	flag.Parse()
	if *in == "" || *out == "" || filepath.Clean(*in) == filepath.Clean(*out) {
		flag.Usage()
		os.Exit(2)
	}
	if err := compiler.Generate(*in, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
