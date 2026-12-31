package boundary

import (
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

var values []string
var backend = flag.String("test.backend", "default", "example package flag")
var enabled = flag.Bool("enabled", false, "test toggle")

func init() {
	flag.Func("value", "add a value", func(v string) error {
		values = append(values, v)
		return nil
	})
}

func TestArguments(t *testing.T) {
	dir := os.Getenv("BOUNDARY_ARGS")
	if dir == "" {
		t.Skip()
	}
	schedtest.Run(t, func(t *testing.T) {
		if *backend != "chosen" {
			t.Errorf("package flag test.backend = %q", *backend)
		}
		if flag.Lookup("test.fullpath").Value.String() != "true" {
			t.Error("lost -fullpath")
		}
		if rel, err := filepath.Rel(filepath.Join(dir, "_artifacts"), t.ArtifactDir()); err != nil || !filepath.IsLocal(rel) {
			t.Errorf("child artifact directory %q outside %q", t.ArtifactDir(), dir)
		}
		if !*enabled || !slices.Equal(values, []string{"first", "-test.run=other"}) || !slices.Equal(flag.Args(), []string{"plain", "-test.run=last"}) || runtime.GOMAXPROCS(0) != 2 {
			t.Fatal(*enabled, values, flag.Args(), runtime.GOMAXPROCS(0))
		}
	})
}
