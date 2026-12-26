//go:build unix

package gosource

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListIncomplete(t *testing.T) {
	dir := t.TempDir()
	const script = `#!/bin/sh
if [ "$1" = list ]; then
	printf '%s' "$PACKAGES"
fi
`
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	const dep = `{"ImportPath":"dependency","Export":"dep.a"}`
	for _, tail := range []string{`{"ImportPath":"target"`, "]", "!"} {
		t.Setenv("PACKAGES", dep+tail)
		e := Build{}.Exports(dir, nil)
		if err := e.Find("target"); err == nil || e.files["target"] != "" {
			t.Errorf("Find with tail %q returned %v, target %q", tail, err, e.files["target"])
		}
		if _, err := (Build{}).Match("target"); err == nil {
			t.Errorf("Match accepted tail %q", tail)
		}
	}
	t.Setenv("PACKAGES", dep+`{"ImportPath":"vendor/target","Export":"target.a"} `)
	e := Build{}.Exports(dir, nil)
	if err := e.Find("target"); err != nil || e.files["target"] != "target.a" {
		t.Fatalf("complete listing returned %v, target %q", err, e.files["target"])
	}
}
