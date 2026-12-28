package schedtest

import (
	"fmt"
	gobuild "go/build"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// Internal tests, external tests and shared memory variants all add
// files to the same overlay. A numeric suffix of 386 must not cause
// Go to drop whichever registration happens to get that number.
func TestBoundaryFileSelection(t *testing.T) {
	const dir = "internal/ssac/testdata/fixed"
	meta, err := gosource.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for i := range 385 {
		files[fmt.Sprintf("earlier%d.go", i)] = ""
	}
	tmp := t.TempDir()
	if err := boundaryFiles(studyPackage(t, dir), meta, tmp, files, nil); err != nil {
		t.Fatal(err)
	}
	if len(files) < 388 {
		t.Fatal("need registrations on both sides of 386")
	}
	for _, arch := range []string{"amd64", "386"} {
		ctx := gobuild.Default
		ctx.GOARCH = arch
		for _, src := range files {
			if src == "" {
				continue
			}
			name := filepath.Base(src)
			if ok, err := ctx.MatchFile(tmp, name); err != nil || !ok {
				t.Errorf("%s excludes %s (err %v)", arch, name, err)
			}
		}
	}
}
