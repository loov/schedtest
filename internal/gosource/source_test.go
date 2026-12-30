package gosource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

// TestFlagsFrom keeps the build settings that select files.
func TestFlagsFrom(t *testing.T) {
	settings := []debug.BuildSetting{
		{Key: "-tags", Value: "foo,bar"},
		{Key: "-race", Value: "true"},
		{Key: "-msan", Value: "false"},
		{Key: "-mod", Value: "vendor"},
		{Key: "-trimpath", Value: "true"},
		{Key: "CGO_ENABLED", Value: "0"},
		{Key: "GOOS", Value: "plan9"},
		{Key: "GOARCH", Value: "arm"},
		{Key: "GOARM", Value: "6"},
		{Key: "vcs.modified", Value: "false"},
	}
	if got, want := flagsFrom(settings, nil), []string{"-tags=foo,bar", "-race", "-mod=vendor"}; !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if got, want := envFrom(settings), []string{"CGO_ENABLED=0", "GOOS=plan9", "GOARCH=arm", "GOARM=6", "GOEXPERIMENT=,"}; !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestInheritedBuildFlags(t *testing.T) {
	for _, tt := range []struct {
		env, want []string
	}{
		{[]string{"-tags=foo", "--race", "-asan=true", "-msan=1"}, []string{"-tags=", "-race=false", "-msan=false", "-asan=false"}},
		{[]string{"--tags=foo", "-tags=", "-race", "-race=false", "-msan=0", "-mod=mod"}, nil},
	} {
		if got := flagsFrom([]debug.BuildSetting{{Key: "GOOS", Value: "linux"}}, tt.env); !slices.Equal(got, tt.want) {
			t.Errorf("%v: got %v, want %v", tt.env, got, tt.want)
		}
	}
}

// writeModule writes a throwaway module and returns its directory.
func writeModule(t *testing.T, files map[string]string) string {
	dir := t.TempDir()
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestResolveErrors reports what go list found wrong instead of a bare
// exit status or an empty file list.
func TestResolveErrors(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"go.mod":       "module m\n\ngo 1.22\n",
		"a/a.go":       "package a\n\nimport _ \"m/missing\"\n",
		"b/b.go":       "package b\n\nimport _ \"m/a\"\n",
		"c/c.go":       "package c\n",
		"c/c_test.go":  "package c\n",
		"c/x_test.go":  "package c_test\n",
		"c/skip_go.go": "//go:build ignore\n\npackage c\n",
	})
	if _, err := Resolve(dir, "./a"); err == nil || !strings.Contains(err.Error(), "m/missing") {
		t.Fatal(err)
	}
	if _, err := Resolve(dir, "./b"); err == nil || !strings.Contains(err.Error(), "m/missing") {
		t.Fatal(err)
	}
	if _, err := Resolve(dir, "./nothing"); err == nil || !strings.Contains(err.Error(), "./nothing") {
		t.Fatal(err)
	}
	pkg, err := List(filepath.Join(dir, "c"))
	if err != nil {
		t.Fatal(err)
	}
	if pkg.ImportPath != "m/c" || pkg.Module.GoVersion != "1.22" || !slices.Equal(pkg.GoFiles, []string{"c.go"}) {
		t.Fatal(pkg)
	}
	if _, err := pkg.TestFiles("skip_go.go"); err == nil {
		t.Fatal("inactive file accepted")
	}
	for _, test := range []string{"c_test.go", "x_test.go"} {
		if _, err := pkg.Files(test, false); err == nil {
			t.Errorf("accepted %s outside go test", test)
		}
	}
	if files, err := pkg.Files("c.go", false); err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	if files, err := pkg.TestFiles("c.go"); err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	files, err := pkg.TestFiles("x_test.go")
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
}

// TestImporterError names the failing import and why go list failed.
func TestImporterError(t *testing.T) {
	dir := writeModule(t, map[string]string{"go.mod": "module m\n\ngo 1.22\n"})
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "x.go", "package x\nimport _ \"m/missing\"\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	imp := Importer(dir, fset, []*ast.File{file})
	if _, err := imp.Import("m/missing"); err == nil || !strings.Contains(err.Error(), "m/missing") || strings.Contains(err.Error(), "open :") {
		t.Fatal(err)
	}
}

// TestImporterLists checks that Resolve answers from the Importer's go
// list call for the packages it covered, without starting go again.
func TestImporterLists(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"go.mod":         "module m\n\ngo 1.22\n",
		"inner/inner.go": "package inner\n\nimport _ \"slices\"\n",
	})
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "x.go", "package x\nimport _ \"m/inner\"\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	Importer(dir, fset, []*ast.File{file})
	t.Setenv("PATH", "")
	for _, path := range []string{"m/inner", "slices"} {
		pkg, err := Resolve(dir, path)
		if err != nil || len(pkg.GoFiles) == 0 {
			t.Errorf("%s: got %v, %v", path, pkg.GoFiles, err)
		}
	}
	if _, err := Resolve(dir, "maps"); err == nil {
		t.Error("maps was not listed, but Resolve did not run go")
	}
}

// TestListScope checks that a staged package listing is shared by the test
// packages in one build, without carrying over flags or a stale listing.
func TestListScope(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"go.mod": "module m\n\ngo 1.26\n",
		"x.go":   "package x\n", "x_test.go": "package x\n", "ext_test.go": "package x_test\n",
	})
	b := Build{}.WithListCache()
	if _, err := b.List(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "")
	if pkg, err := (Build{Context: b.Context}).List(dir); err != nil || len(pkg.TestGoFiles) != 1 || len(pkg.XTestGoFiles) != 1 {
		t.Fatalf("shared listing: %v, %v", pkg, err)
	}
	b.Flags = []string{"-tags=other"}
	if _, err := b.List(dir); err == nil {
		t.Fatal("listing leaked across flags")
	}
	if _, err := List(dir); err == nil {
		t.Fatal("listing leaked across builds")
	}
}

// TestRelativeOverlay lists and reads a package in another directory
// through an overlay that a relative path names, as the go command run here
// would.
func TestRelativeOverlay(t *testing.T) {
	dir := writeModule(t, map[string]string{"go.mod": "module m\n\ngo 1.22\n", "c/c.go": "package c\n", "new": "package c\n\nconst New = 1\n"})
	data, err := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(dir, "c/new.go"): filepath.Join(dir, "new")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "overlay.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, flag := range []string{"-overlay=overlay.json", "--overlay=overlay.json"} {
		build := Build{Flags: []string{flag}}
		pkg, err := build.List(filepath.Join(dir, "c"))
		if err != nil || !slices.Equal(pkg.GoFiles, []string{"c.go", "new.go"}) {
			t.Errorf("%s: listed %v, %v", flag, pkg.GoFiles, err)
		}
		if data, err := build.ReadFile(filepath.Join(dir, "c/new.go")); err != nil || !strings.Contains(string(data), "New") {
			t.Errorf("%s: read %q, %v", flag, data, err)
		}
	}
}

// TestReadFileOverlay reads a file through different overlays.
func TestReadFileOverlay(t *testing.T) {
	dir := writeModule(t, map[string]string{"a.go": "disk", "one": "one", "two": "two"})
	read := func(overlay string) (string, error) {
		data, err := Build{Flags: []string{"-overlay=" + filepath.Join(dir, overlay)}}.ReadFile(filepath.Join(dir, "a.go"))
		return string(data), err
	}
	for _, want := range []string{"one", "two", "one"} {
		data, err := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(dir, "a.go"): filepath.Join(dir, want)}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, want+".json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if got, err := read(want + ".json"); err != nil || got != want {
				t.Fatalf("got %q, %v; want %q", got, err, want)
			}
		}
	}
	for range 2 {
		if got, err := read("a.go"); err == nil {
			t.Fatalf("read %q through a broken overlay", got)
		}
	}
}

// TestOverlayAlias checks that go list and ReadFile both apply an
// overlay only to the spelling of the path in its Replace map.
func TestOverlayAlias(t *testing.T) {
	const disk, replacement = "package a\n", "//go:build ignore\n\npackage a\n"
	dir := writeModule(t, map[string]string{
		"go.mod": "module m\n\ngo 1.26\n",
		"a/x.go": disk, "a/y.go": disk, "b/x.go": disk, "new": replacement,
	})
	if err := os.Symlink(filepath.Join(dir, "a"), filepath.Join(dir, "alias")); err != nil {
		t.Skip(err)
	}
	data, err := json.Marshal(map[string]any{"Replace": map[string]string{
		filepath.Join(dir, "a/x.go"): filepath.Join(dir, "new"),
		filepath.Join(dir, "b/x.go"): "",
	}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	build := Build{Flags: []string{"-overlay=missing", "--overlay=" + path}}
	for name, want := range map[string]string{"a": replacement, "alias": disk} {
		pkg, err := build.Resolve(dir, "./"+name)
		if err != nil || slices.Contains(pkg.GoFiles, "x.go") != (want == disk) {
			t.Fatalf("%s: files %v, %v", name, pkg.GoFiles, err)
		}
		if got, err := build.ReadFile(filepath.Join(pkg.Dir, "x.go")); err != nil || string(got) != want {
			t.Fatalf("%s: got %q, %v", name, got, err)
		}
	}
	if _, err := build.ReadFile(filepath.Join(dir, "b/x.go")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(10, func() { _, _ = replacements(path) }); n > 0 {
		t.Fatalf("%v allocations on overlay hit", n)
	}
}

func BenchmarkReadFileOverlay(b *testing.B) {
	dir := b.TempDir()
	replace := map[string]string{}
	for i := range 500 {
		replace[filepath.Join(dir, fmt.Sprint(i, "_test.go"))] = filepath.Join(dir, "generated", fmt.Sprint(i, "_test.go"))
	}
	data, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		b.Fatal(err)
	}
	overlay, file := filepath.Join(dir, "overlay.json"), filepath.Join(dir, "a.go")
	for name, data := range map[string][]byte{overlay: data, file: nil} {
		if err := os.WriteFile(name, data, 0o600); err != nil {
			b.Fatal(err)
		}
	}
	build := Build{Flags: []string{"-overlay=" + overlay}}
	for b.Loop() {
		if _, err := build.ReadFile(file); err != nil {
			b.Fatal(err)
		}
	}
}

// TestCanceledBuild stops go list with its context.
func TestCanceledBuild(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b := Build{Context: ctx}
	if _, err := b.Match("."); !errors.Is(err, context.Canceled) {
		t.Error("Match:", err)
	}
	if _, err := b.List(t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Error("List:", err)
	}
}

// TestGOFLAGS splits GOFLAGS like the go command, which reports each value
// it cannot read when it runs go list.
func TestGOFLAGS(t *testing.T) {
	dir := writeModule(t, map[string]string{"go.mod": "module m\n\ngo 1.22\n", "m.go": "package m\n", "env": "GOFLAGS='-tags=from file'\n"})
	for _, tt := range []struct {
		value, env string
		want       []string
		err        string
	}{
		{value: "", env: "off"},
		{value: "-json -tags=a", want: []string{"-json", "-tags=a"}},
		{value: " -race\t--tags=a,b ", want: []string{"-race", "--tags=a,b"}},
		{value: `'-ldflags=-X "p.v=1"' "-tags=a 'b'"`, want: []string{`-ldflags=-X "p.v=1"`, "-tags=a 'b'"}},
		{value: `-installsuffix='a`, want: []string{"-installsuffix='a"}},
		{env: filepath.Join(dir, "env"), want: []string{"-tags=from file"}},
		{value: "'-tags=a", err: "unterminated ' string"},
		{value: "-C=sub", err: "-C flag must be first flag"}, // from standard error
	} {
		t.Setenv("GOFLAGS", tt.value)
		t.Setenv("GOENV", tt.env)
		got, err := Build{}.GOFLAGS()
		_, listErr := List(dir)
		if !slices.Equal(got, tt.want) || (err == nil) != (tt.err == "") || err != nil && !strings.Contains(err.Error(), tt.err) {
			t.Errorf("%q: got %q, %v", tt.value, got, err)
		}
		if tt.err != "" && (listErr == nil || !strings.Contains(listErr.Error(), tt.err)) || tt.err == "" && listErr != nil {
			t.Errorf("%q: go list: %v", tt.value, listErr)
		}
	}
}

// TestSingleGoList keeps every go list and go env call in this package,
// where the context of the caller applies and errors hold the output.
func TestSingleGoList(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if filepath.Dir(rel) == filepath.Join("internal", "gosource") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, name := range []string{"list", "env"} {
			if strings.Contains(string(data), `"go", "`+name+`"`) {
				t.Errorf("%s runs go %s directly; use internal/gosource", rel, name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestOverlayEntries refuses relative entries. Go accepts them, but their
// meaning depends on a directory that a test binary does not know.
func TestOverlayEntries(t *testing.T) {
	dir := writeModule(t, map[string]string{"go.mod": "module m\n\ngo 1.26\n", "sub/x.go": "package sub\n", "new": "package sub\n"})
	src := filepath.Join(dir, "sub", "x.go")
	for i, replace := range []map[string]string{{"sub/x.go": filepath.Join(dir, "new")}, {src: "new"}, {src: ""}} {
		data, err := json.Marshal(map[string]any{"Replace": replace})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, fmt.Sprintf("overlay%d.json", i))
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		build := Build{Flags: []string{"-overlay=" + path}}
		if i == 2 {
			if _, err := replacements(path); err != nil {
				t.Error(err)
			}
			continue
		}
		if _, err := build.ReadFile(src); err == nil || !strings.Contains(err.Error(), "absolute") {
			t.Error(i, err)
		}
		if _, err := build.List(filepath.Dir(src)); err == nil || !strings.Contains(err.Error(), "absolute") {
			t.Error(i, err)
		}
	}
}

func TestImporterGOFLAGS(t *testing.T) {
	// Installed tools follow the user's GOFLAGS, not their own build.
	installed := Installed
	Installed = true
	defer func() { Installed = installed }()
	dir := writeModule(t, map[string]string{
		"go.mod":     "module m\n\ngo 1.22\n",
		"inner/a.go": "//go:build a\n\npackage inner\n",
		"inner/b.go": "//go:build b\n\npackage inner\n",
	})
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "x.go", "package x\nimport _ \"m/inner\"\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range []string{"a", "b"} {
		t.Setenv("GOFLAGS", "-tags="+tag)
		Importer(dir, fset, []*ast.File{file})
	}
	t.Setenv("GOFLAGS", "-tags=a")
	t.Setenv("PATH", "")
	pkg, err := Resolve(dir, "m/inner")
	if err != nil || !slices.Equal(pkg.GoFiles, []string{"a.go"}) {
		t.Fatal(pkg.GoFiles, err)
	}
}

func TestRelativeListKey(t *testing.T) {
	build := Build{}.WithListCache()
	for _, name := range []string{"first", "second"} {
		dir := writeModule(t, map[string]string{"go.mod": "module " + name + "\n\ngo 1.26\n", "x.go": "package x\n"})
		t.Chdir(dir)
		pkg, err := build.List(".")
		if err != nil || pkg.ImportPath != name {
			t.Errorf("wanted %s, got %s: %v", name, pkg.ImportPath, err)
		}
	}
}
func TestUnknownGOFLAGS(t *testing.T) {
	dir := writeModule(t, map[string]string{"x.go": "package x"})
	t.Setenv("GOENV", filepath.Join(dir, "missing"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b := Build{Context: ctx}
	if _, err := b.ReadFile(filepath.Join(dir, "x.go")); !errors.Is(err, context.Canceled) {
		t.Errorf("read: %v", err)
	}
	if _, err := b.OverlayFiles(); !errors.Is(err, context.Canceled) {
		t.Errorf("overlay: %v", err)
	}
}

// TestOverlayPaths follows Go's lexical cleaning on both sides of Replace.
// The directory named by the canceled component need not exist.
func TestOverlayPaths(t *testing.T) {
	dir := writeModule(t, map[string]string{"x.go": "disk", "new": "replacement"})
	t.Chdir(dir)
	file := filepath.Join(dir, "x.go")
	dirty := dir + "/absent/../"
	for i, replace := range []map[string]string{
		{file: dirty + "new"},
		{dirty + "x.go": filepath.Join(dir, "new")},
		{file: "", dirty + "x.go": filepath.Join(dir, "new")},
	} {
		data, err := json.Marshal(map[string]any{"Replace": replace})
		if err != nil {
			t.Fatal(err)
		}
		path := fmt.Sprintf("overlay%d.json", i)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		b := Build{Flags: []string{"-overlay=" + path}}
		if len(replace) > 1 {
			if _, err := b.OverlayFiles(); err == nil {
				t.Error("accepted a duplicate path")
			}
			continue
		}
		for _, name := range []string{file, "x.go", dirty + "x.go"} {
			if got, err := b.ReadFile(name); err != nil || string(got) != "replacement" {
				t.Errorf("%d: %s: %q, %v", i, name, got, err)
			}
		}
	}
}

// TestTemplateJSON exercises the installed command's target query and an
// import not known to the initial batch, both of which use go list -f.
func TestTemplateJSON(t *testing.T) {
	installed := Installed
	Installed = true
	defer func() { Installed = installed }()
	t.Setenv("GOFLAGS", "-json")
	dir := writeModule(t, map[string]string{
		"go.mod": "module m\n\ngo 1.26\n",
		"x.go":   "package x\n",
	})
	b := Build{}
	if _, err := b.Sizes(dir); err != nil {
		t.Error(err)
	}
	if _, err := b.Importer(dir, token.NewFileSet(), nil).Import("m"); err != nil {
		t.Error(err)
	}
}

// TestDefaultGOENV changes where go env looks for its settings without
// changing GOENV or GOFLAGS.
func TestDefaultGOENV(t *testing.T) {
	t.Setenv("GOENV", "")
	t.Setenv("GOFLAGS", "")
	for _, tag := range []string{"first", "second"} {
		home := t.TempDir()
		for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "AppData", "home"} {
			t.Setenv(key, home)
		}
		dir, err := os.UserConfigDir()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "go"), 0700); err != nil {
			t.Fatal(err)
		}
		want := "-tags=" + tag
		if err := os.WriteFile(filepath.Join(dir, "go", "env"), []byte("GOFLAGS="+want+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := (Build{}).GOFLAGS(); err != nil || !slices.Equal(got, []string{want}) {
			t.Errorf("got %q, %v, want %s", got, err, want)
		}
	}
}

// TestImporterWorkspace switches between two workspaces providing different
// packages at the same import path.
func TestImporterWorkspace(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"root/go.mod":   "module example.com/root\n\ngo 1.26\n",
		"first/go.mod":  "module example.com/dep\n\ngo 1.26\n",
		"second/go.mod": "module example.com/dep\n\ngo 1.26\n",
		"first/a.go":    "package dep\n",
		"second/b.go":   "package dep\n",
		"first.work":    "go 1.26\nuse ./root\nuse ./first\n",
		"second.work":   "go 1.26\nuse ./root\nuse ./second\n",
	})
	root := filepath.Join(dir, "root")
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "x.go", "package x\nimport _ \"example.com/dep\"\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWORK", filepath.Join(dir, "first.work"))
	Importer(root, fs, []*ast.File{file})
	for _, name := range []string{"first", "second"} {
		t.Setenv("GOWORK", filepath.Join(dir, name+".work"))
		got, err := Resolve(root, "example.com/dep")
		if err != nil || filepath.Base(got.Dir) != name {
			t.Errorf("%s: got %q, %v", name, got.Dir, err)
		}
	}
}

func TestBuildCacheDir(t *testing.T) {
	parent, child := t.TempDir(), t.TempDir()
	t.Setenv("GOCACHE", parent)
	for _, tc := range []struct{ dir, want string }{{child, child}, {"", parent}} {
		b := Build{Context: t.Context(), CacheDir: tc.dir}
		out, err := b.goCommand(".", "env", "GOCACHE")
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(string(out)); got != tc.want {
			t.Fatalf("GOCACHE = %q, want %q", got, tc.want)
		}
	}
}
