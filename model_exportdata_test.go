package schedtest

import (
	"bytes"
	"go/ast"
	"go/token"
	"go/types"
	"io"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/gcexportdata"
)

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
