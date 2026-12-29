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
	exit "${EXIT:-0}"
fi
`
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	const dep = `{"ImportPath":"dependency","Export":"dep.a"}`
	for _, tail := range []string{"", `{"ImportPath":"target"`, "]", "!"} {
		if tail == "" {
			t.Setenv("EXIT", "1")
		} else {
			t.Setenv("EXIT", "0")
		}
		t.Setenv("PACKAGES", dep+tail)
		e := Build{}.Exports(dir, nil)
		if err := e.Find("target"); err == nil || e.files["target"] != "" {
			t.Errorf("Find with tail %q returned %v, target %q", tail, err, e.files["target"])
		}
		key, err := (Build{}).listKey(dir, "dependency")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := listed.Load(key); ok || len(e.files) > 0 || len(e.TakeDeps()) > 0 {
			t.Errorf("published partial listing with tail %q", tail)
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

// A relocated go command can select another root even if the build
// settings and package records happen to be identical.
func TestInputToolchain(t *testing.T) {
	dir := t.TempDir()
	const script = `#!/bin/sh
case "$1" in
env) if [ "$3" = GOROOT ]; then echo "$CHILDROOT"; fi ;;
list) echo '{"Dir":"/module","ImportPath":"p","BuildID":"id","GoFiles":["p.go"]}' ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	key := func(root string) [32]byte {
		t.Setenv("CHILDROOT", root)
		key, err := (Build{}).TestInputs(dir, "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	if key("/go/a") == key("/go/b") {
		t.Error("reused key after moving toolchain")
	}
}
