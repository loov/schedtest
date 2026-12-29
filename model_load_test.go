package schedtest

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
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
