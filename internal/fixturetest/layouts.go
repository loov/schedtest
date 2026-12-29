//go:build !schedtest_ssa

package fixturetest

import (
	"embed"
	"io/fs"

	"github.com/loov/schedtest/internal/ssac"
)

// Layouts adds ordinary Go tests that refer to private generated types.
// Embedding the sources makes them inputs to both test caches without
// exposing the generated names to the managed source loader.
func Layouts(files embed.FS) {
	names, err := fs.Glob(files, "_layout/*.go")
	if err != nil {
		panic(err)
	}
	if len(names) == 0 {
		panic("missing layout tests")
	}
	for _, name := range names {
		src, err := files.ReadFile(name)
		if err != nil {
			panic(err)
		}
		ssac.LayoutTests = append(ssac.LayoutTests, src)
	}
}
