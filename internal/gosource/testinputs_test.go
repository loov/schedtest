package gosource

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// Only the staged paths change between equivalent commands. A source
// edit of the same size must invalidate either half of the build.
func TestStagedTestInputs(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"go.mod": "module m\n\ngo 1.26\n",
		"x.go":   "package m\n",
	})
	old := command.Current
	defer func() { command.Current = old }()
	key := func(parent, child string) [32]byte {
		t.Helper()
		stage := writeModule(t, map[string]string{
			"parent.go": "//go:build !child\n\npackage m\nconst n = " + parent + "\n",
			"child.go":  "//go:build child\n\npackage m\nconst n = " + child + "\n",
		})
		files := map[string]string{
			filepath.Join(dir, "a_test.go"): filepath.Join(stage, "parent.go"),
			filepath.Join(dir, "b_test.go"): filepath.Join(stage, "child.go"),
		}
		data, err := json.Marshal(map[string]any{"Replace": files})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(stage, "source.json")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		command.Current = command.Request{Overlay: path}
		got, err := (Build{Context: t.Context()}).TestInputs(dir, "child", nil)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := key("1", "2")
	if got := key("1", "2"); got != want {
		t.Error("restaging the same source invalidated the binary")
	}
	if got := key("3", "2"); got == want {
		t.Error("missed an edit to the source used for analysis")
	}
	if got := key("1", "3"); got == want {
		t.Error("missed an edit to the source used for compilation")
	}
}

func TestVariantPaths(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "lib")
	graph := func(path string) []inputPackage {
		return []inputPackage{{Dir: path, GoFiles: []string{"setup.go"}}}
	}
	relative := map[string][]byte{"setup.go": []byte("changed")}
	abs := filepath.Join(lib, "setup.go")
	got, err := variantPaths(graph(lib), relative)
	if err != nil || string(got[abs]) != "changed" {
		t.Fatal(got, err)
	}
	for _, test := range []struct {
		graph []inputPackage
		edits map[string][]byte
	}{
		{append(graph(dir), graph(lib)...), relative},
		{graph(lib), map[string][]byte{"setup.go": nil, abs: nil}},
		{graph(lib), map[string][]byte{"missing.go": nil}},
		{graph(lib), map[string][]byte{filepath.Join("lib", "setup.go"): nil}},
	} {
		if _, err := variantPaths(test.graph, test.edits); err == nil {
			t.Errorf("cached ambiguous or unresolved edit %v", test.edits)
		}
	}
}

func TestIncompleteInputGraph(t *testing.T) {
	if _, err := inputGraph(nil); err == nil {
		t.Error("accepted an empty graph")
	}
	dir := t.TempDir()
	data, err := json.Marshal(Package{Dir: dir, GoFiles: []string{"file.go"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tail := range []string{"]", "}", "{"} {
		if _, err := inputGraph(append(data, tail...)); err == nil {
			t.Errorf("accepted trailing %q", tail)
		}
	}
}

func TestChildTags(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"go.mod": "module m\n\ngo 1.26\n",
		"x.go":   "package m\n",
		"y.go":   "//go:build child && a && b\n\npackage m\n",
	})
	for _, tags := range []string{"a,b", "a b", "'a' 'b'"} {
		b := Build{Flags: []string{"-tags=" + tags}}
		f := b.TestFlags(nil, "child")
		data, err := b.goList(dir, append(f, "-f={{len .GoFiles}}", ".")...)
		if err != nil || string(data) != "2\n" {
			t.Errorf("tags %q: %v, %s", tags, err, data)
		}
	}
}

func TestChildFileKinds(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"go.mod": "module m\n\ngo 1.26\n",
		"x.go":   "package m\n",
		"x.s":    "// assembly dependency\n",
		"x.h":    "// header dependency\n",
	})
	seen := map[string]bool{}
	_, err := (Build{}).TestInputs(dir, "child", &TestLog{Observe: func(path string) { seen[path] = true }})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"x.go", "x.s", "x.h"} {
		if !seen[filepath.Join(dir, name)] {
			t.Errorf("missing %s", name)
		}
	}
}

func TestUnresolvedOverlayInputs(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"go.mod": "module m\n\ngo 1.26\n",
		"x.go":   "package m\n",
		"y.go":   "//go:build child\n\npackage m\n",
	})
	seen := map[string]bool{}
	_, err := (Build{}).TestInputs(dir, "child", &TestLog{Observe: func(path string) { seen[path] = true }}, map[string][]byte{"lib/count.go": nil})
	if err == nil {
		t.Error("cached an unresolved overlay")
	}
	for _, name := range []string{"x.go", "y.go"} {
		if !seen[filepath.Join(dir, name)] {
			t.Errorf("missing %s", name)
		}
	}
}

func TestChildOutsideRoot(t *testing.T) {
	sibling := writeModule(t, map[string]string{
		"go.mod": "module other\n\ngo 1.26\n",
		"x.go":   "package other\n",
		"tag.go": "//go:build child\n\npackage other\n",
	})
	dir := writeModule(t, map[string]string{
		"go.mod":    "module m\n\ngo 1.26\nrequire other v0.0.0\nreplace other => " + filepath.ToSlash(sibling) + "\n",
		"x.go":      "package m\n",
		"use.go":    "//go:build !plain\n\npackage m\nimport _ \"other\"\n",
		"x_test.go": "//go:build !child\n\npackage m\nimport \"testing\"\nfunc TestX(*testing.T){}\n",
		"y_test.go": "//go:build child\n\npackage m\nimport \"testing\"\nfunc TestY(*testing.T){}\n",
	})
	for _, tag := range []string{"plain", "child", "shared"} {
		log := &TestLog{Observe: func(string) {}}
		key, err := (Build{}).TestInputs(dir, tag, log)
		if err != nil || key == [32]byte{} {
			t.Fatalf("%s: missing binary key: %v", tag, err)
		}
		if log.Incomplete != (tag != "plain") {
			t.Errorf("%s: incomplete %v", tag, log.Incomplete)
		}
	}
}

func TestChildEmbedDirectories(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"go.mod":           "module m\n\ngo 1.26\n",
		"x.go":             "package m\n",
		"y_test.go":        "//go:build child\n\npackage m\nimport \"embed\"\n//go:embed all:assets data/*/readme*\nvar f embed.FS\n",
		"assets/one":       "one",
		"data/docs/readme": "text",
	})
	empty := []string{"assets/deep/sub", "data/more", "assets/.hidden/more"}
	for _, name := range empty {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	log := &TestLog{Observe: func(path string) { seen[path] = true }}
	if _, err := (Build{}).TestInputs(dir, "child", log); err != nil || log.Incomplete {
		t.Fatalf("incomplete test log %v, %v", log.Incomplete, err)
	}
	for _, name := range empty {
		if !seen[filepath.Join(dir, name)] {
			t.Errorf("missing %s", name)
		}
	}
}

func TestInputModuleVersion(t *testing.T) {
	version := &inputModule{Version: "v1.0.0"}
	if !version.versioned() || !(&inputModule{Replace: version}).versioned() {
		t.Error("versioned module disabled result caching")
	}
	if (&inputModule{Version: "v1.0.0", Replace: &inputModule{}}).versioned() {
		t.Error("treated a local replacement as immutable")
	}
}

func TestChildSelectionInputs(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"go.mod":         "module m\n\ngo 1.27\n",
		"x.go":           "package m\n",
		"alternate.mod":  "module m\n\ngo 1.27\n",
		"workspace.work": "go 1.27\n\nuse .\n",
		"overlay.json":   "{}",
	})
	other := writeModule(t, map[string]string{"overlay.json": "{}"})
	for _, tc := range []struct {
		name, flag, path string
		outside          bool
	}{
		{"module", "modfile", filepath.Join(dir, "alternate.mod"), false},
		{"workspace", "", filepath.Join(dir, "workspace.work"), false},
		{"overlay", "overlay", filepath.Join(dir, "overlay.json"), false},
		{"outside", "overlay", filepath.Join(other, "overlay.json"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOWORK", "off")
			var b Build
			if tc.flag == "" {
				t.Setenv("GOWORK", tc.path)
			} else {
				b.Flags = []string{"-" + tc.flag + "=" + tc.path}
			}
			seen := map[string]bool{}
			log := &TestLog{Observe: func(path string) { seen[path] = true }}
			if _, err := b.TestInputs(dir, "child", log); err != nil {
				t.Fatal(err)
			}
			if !seen[tc.path] || log.Incomplete != tc.outside {
				t.Errorf("observed %s = %v, incomplete = %v", tc.path, seen[tc.path], log.Incomplete)
			}
		})
	}
}
