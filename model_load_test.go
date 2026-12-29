package schedtest

import (
	"bytes"
	"go/ast"
	"go/token"
	"go/types"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/gcexportdata"
	"golang.org/x/tools/go/ssa"
)

func TestOverlayImportCycles(t *testing.T) {
	meta, err := gosource.List("internal/modeltest")
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(meta.Dir, "overlay.go")
	a := filepath.Join(meta.Dir, "../symcheck/symcheck.go")
	b := filepath.Join(meta.Dir, "../statekey/key.go")
	const left = "\nimport _ \"github.com/loov/schedtest/internal/symcheck\""
	const right = "\nimport _ \"github.com/loov/schedtest/internal/statekey\""
	const back = "\nimport _ \"github.com/loov/schedtest/internal/modeltest\""
	for _, tc := range []struct {
		name, fromA, fromB string
		cycle              bool
	}{
		{"self", left, "", true},
		{"mutual", right, left, true},
		{"root", back, "", true},
		{"diamond", right, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string][]byte{
				root: []byte("package modeltest" + left + right),
				a:    []byte("package symcheck" + tc.fromA),
				b:    []byte("package statekey" + tc.fromB),
			}
			_, err := loadOverlay(meta, []string{root}, files)
			if !tc.cycle {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "import cycle") {
				t.Fatalf("expected import cycle, got %v", err)
			}
		})
	}
}

func TestOverlayInputPublication(t *testing.T) {
	meta, err := gosource.List("internal/modeltest")
	if err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(meta.Dir, "host.go")
	edit := filepath.Join(meta.Dir, "edit.go")
	inputs := make(overlayInputs)
	load := func(file, code string) (*ssa.Package, error) {
		return loadOverlayFiles(meta, []string{file}, map[string][]byte{file: []byte("package modeltest\n" + code)}, inputs, nil)
	}
	original, err := load(host, "var X int")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := load(edit, "var X missing"); err == nil || len(inputs) != 1 {
		t.Errorf("failed load retained %d inputs: %v", len(inputs), err)
	}
	// net/http's export data names bufio types. Their identity can
	// force a second type check with bufio loaded first.
	edited, err := load(edit, "import (_ \"net/http\"; _ \"bufio\")\nvar X int")
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 2 || inputs.variable(original, original.Var("X").Pos()) == nil || inputs.variable(edited, edited.Var("X").Pos()) == nil {
		t.Errorf("expected host and edited inputs, got %d", len(inputs))
	}
}

// TestExportReader reads a package from the file that this Go version lists
// and from bare export data, which Go lists from 1.28 on.
func TestExportReader(t *testing.T) {
	read := func(data []byte) (*types.Package, error) {
		r, err := exportReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		return gcexportdata.Read(r, token.NewFileSet(), map[string]*types.Package{}, "errors")
	}
	f, err := gosource.Build{}.ExportLookup(".", []*ast.File(nil))("errors")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	listed, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := read(listed)
	if err != nil {
		t.Fatal(err)
	}
	var indexed bytes.Buffer
	if err := gcexportdata.Write(&indexed, nil, pkg); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"indexed": indexed.Bytes()}
	if bytes.HasPrefix(listed, []byte("!<arch>")) {
		// The unified format of the compiler, as the archive holds it.
		r, err := exportReader(bytes.NewReader(listed))
		if err != nil {
			t.Fatal(err)
		}
		if files["unified"], err = io.ReadAll(r); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range files {
		pkg, err := read(data)
		if err != nil || pkg.Scope().Lookup("New") == nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for data, want := range map[string]string{"": "empty", "!<arch>\nbroken": "", "future format": "unexpected"} {
		if _, err := read([]byte(data)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", data, err)
		}
	}
}
