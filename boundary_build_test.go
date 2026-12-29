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
	if err := writePackageMachines(loadTestPackage(t, dir), meta, tmp, files, nil); err != nil {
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
	pkg := loadTestPackage(t, dir)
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
			link := newTestLinker(meta, t.TempDir(), files)
			c := link.compiler(pkg)
			if err := c.compile(link.meta, pkg, nil, nil, []*ssa.Function{pkg.Func(test.name)}); err != nil {
				t.Fatal(err)
			}
			if err := c.finish(); err != nil {
				t.Fatal(err)
			}
			if err := link.finish(pkg); err != nil {
				t.Fatal(err)
			}
			// Allow one source lookup and one block library.
			if len(files) != test.files+2 {
				t.Fatalf("got %d files, want %d", len(files), test.files+2)
			}
		})
	}
}

func TestImportedSetupSignatures(t *testing.T) {
	pkg := loadTestPackage(t, "internal/ssac/testdata/importsigs")
	for name, want := range map[string]bool{
		"ordinary": true, "withCase": true, "linear": true, "linearCase": true,
		"empty": false, "other": false, "helper": false, "extra": false,
		"generic": false, "variadic": false, "result": false,
	} {
		fn := pkg.Func(name)
		if importedSetup(fn.Signature) != want {
			t.Errorf("%s: want imported setup %t", name, want)
		}
	}
}

func TestVariantOwners(t *testing.T) {
	const dir = "internal/ssac/testdata/variants"
	pkg := loadTestPackage(t, dir)
	meta := gosource.Package{ImportPath: pkg.Pkg.Path()}
	owner := pkg.Func("literal")
	root := owner.AnonFuncs[0]
	sibling := pkg.Func("setup")
	roots := []*ssa.Function{root, sibling}
	v := sourceVariant{id: "edit"}
	if got := v.selectRoots(meta, roots); len(got) != 2 {
		t.Fatalf("unrestricted variant selected %d roots", len(got))
	}
	key := sourceVariants{v}.key()
	for _, fn := range []*ssa.Function{owner, root, sibling} {
		want := root
		if fn == sibling {
			want = sibling
		}
		pos := pkg.Prog.Fset.Position(fn.Pos())
		for _, file := range []string{pos.Filename, filepath.Join(meta.ImportPath, filepath.Base(pos.Filename))} {
			v.owners = []variantOwner{{file, pos.Line}}
			if got := v.selectRoots(meta, roots); len(got) != 1 || got[0] != want {
				t.Errorf("owner %s:%d selected %v, want %v", file, pos.Line, got, want)
			}
			if (sourceVariants{v}).key() == key {
				t.Error("variant cache ignores owners")
			}
		}
	}
	v.owners = []variantOwner{{"other.go", 1}}
	if got := v.selectRoots(meta, roots); len(got) != 0 {
		t.Errorf("owner in another package selected %v", got)
	}
}

func writePackageMachines(pkg *ssa.Package, meta gosource.Package, dir string, files map[string]string, frames map[*ssa.Function]*ssa.Function) error {
	link := newTestLinker(meta, dir, files)
	c := link.compiler(pkg)
	if err := c.compile(link.meta, pkg, frames, nil, setupRoots(pkg)); err != nil {
		return err
	}
	if err := c.finish(); err != nil {
		return err
	}
	return link.finish(pkg)
}

func TestVariantOwnerLinePaths(t *testing.T) {
	const dir = "internal/ssac/testdata/linepaths"
	meta, err := gosource.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	pkg := loadTestPackage(t, dir)
	for _, prefix := range []string{meta.Dir, meta.ImportPath} {
		file := filepath.Join(prefix, "b", "setup.go")
		v := sourceVariant{owners: []variantOwner{{file, 10}}}
		got := v.selectRoots(meta, setupRoots(pkg))
		if len(got) != 1 || got[0] != pkg.Func("second") {
			t.Errorf("%s selected %v", file, got)
		}
	}
}

// A mutation audit can bind many edits to one setup.
func BenchmarkSetupIndex(b *testing.B) {
	file := sourceFile{"example.org/p/setup.go", "/src/p/setup.go"}
	addr := setupAddress{file, file, 1}
	for _, n := range []int{32, 1024} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			keys := make([]selection, n)
			for i := range keys {
				keys[i].variant = fmt.Sprintf("%064x", i)
			}
			b.ReportAllocs()
			for b.Loop() {
				index := setupIndex{}
				for _, key := range keys {
					index.add(addr, key, "factory")
				}
				index.source()
			}
		})
	}
}

func TestLookupScope(t *testing.T) {
	runGoTests(t, "internal/ssac/testdata/lookupnames", "TestNames")
	runGoTests(t, "internal/ssac/testdata/truth", "TestShared")
}
