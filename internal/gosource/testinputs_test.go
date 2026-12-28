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
		got, err := (Build{Context: t.Context()}).TestInputs(dir, "child")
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
