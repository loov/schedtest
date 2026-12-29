package schedtest

import (
	"fmt"
	gobuild "go/build"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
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

// Both a scalar input and a single-parameter setup can use the same
// generated factory in the two modes. A lock needs separate history.
func TestBoundarySharedFactories(t *testing.T) {
	const dir = "internal/ssac/testdata/boundary"
	meta, err := gosource.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	pkg := studyPackage(t, dir)
	for _, test := range []struct {
		name  string
		files int
	}{
		{"stepsOnly", 1},
		{"stepsOnlyCase", 1},
		{"sharedLock", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := map[string]string{}
			if err := writeMachineRoots(pkg, meta, t.TempDir(), files, nil, nil, []*ssa.Function{pkg.Func(test.name)}); err != nil {
				t.Fatal(err)
			}
			// Managed blocks share one additional file across factories.
			if len(files) != test.files+1 {
				t.Fatalf("got %d files, want %d", len(files), test.files+1)
			}
		})
	}
}

func TestImportedSetupSignatures(t *testing.T) {
	pkg := studyPackage(t, "internal/ssac/testdata/importsigs")
	for name, want := range map[string]bool{
		"ordinary": true, "withCase": true, "linear": true, "linearCase": true,
		"empty": false, "other": false, "helper": false, "extra": false,
		"generic": false, "variadic": false, "result": false,
	} {
		fn := pkg.Func(name)
		if importedSetup(fn) != want || importedSetup(&ssa.Function{Signature: fn.Signature}) != want {
			t.Errorf("%s: want imported setup %t with and without a body", name, want)
		}
	}
}
