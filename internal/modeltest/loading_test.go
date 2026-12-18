package modeltest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest"
)

// TestLoading runs the packages in testdata/loading as their own module.
// Each checks that the interpreter loads the same program the Go tool
// compiled: build tags, external tests, file language versions and
// package names that collide with the standard library.
func TestLoading(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test in a separate module")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/loading")); err != nil {
		t.Fatal(err)
	}
	mod := fmt.Sprintf("module loading\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-mod=mod", "-count=1", "-tags=schedtestprobe", "-trimpath", "./...")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

type aliased struct{ n int }

type alias = aliased

func (a *alias) get() int { return a.n }

// fixedGet replaces the method declared on the alias.
func fixedGet(*aliased) int { return 3 }

// TestAliasReceiver names a method declared through an alias receiver.
func TestAliasReceiver(t *testing.T) {
	cfg := schedtest.ModelConfig{Replace: map[string]string{"modeltest.aliased.get": schedtest.Replacement(fixedGet)}}
	cfg.Check(t, func(s *schedtest.Scenario) {
		var v alias
		s.Go("read", func(*schedtest.Actor) {
			if v.get() != 3 {
				panic("replacement not applied")
			}
		})
	}, schedtest.Options{})
}

// TestAliasMethod calls a method declared through an alias receiver.
func TestAliasMethod(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		v := alias{n: 2}
		s.Go("read", func(*schedtest.Actor) {
			if v.get() != 2 {
				panic("wrong value")
			}
		})
	}, schedtest.Options{})
}

type suite struct{}

// check compiles a scenario literal declared inside a method.
func (suite) check(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		s.Go("step", func(a *schedtest.Actor) { a.Step("once") })
	}, schedtest.Options{})
}

// TestMethodScenario finds a scenario literal inside a method.
func TestMethodScenario(t *testing.T) { suite{}.check(t) }
