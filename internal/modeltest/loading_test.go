package modeltest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// TestLoading runs the packages in testdata/loading as their own module.
// Each checks that the compiler loads the same program the Go tool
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
	// Go omits nested modules from the module zip. Restore the fixture's
	// go.mod only after copying it out of the source tree.
	dep := filepath.Join(dir, "sync", "go.mod")
	if err := os.Rename(dep+".txt", dep); err != nil {
		t.Fatal(err)
	}
	mod := fmt.Sprintf("module loading\n\ngo 1.27.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\nreplace golang.org/x/sync => ./sync\n", root)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"test", "-mod=mod", "-count=1", "-tags=schedtestprobe", "-trimpath", "./..."},
		{"test", "-mod=mod", "-count=1", "-ldflags=-X loading/preset.version=1 '-X=loading/preset.built=a b' --X loading/preset/dep.Version=1 -X=loading/preset/dep.Unset=1", "./preset"},
		{"test", "-mod=mod", "-count=1", "-ldflags=unmatched/pkg=-X loading/preset.version=1", "./preset"},
		{"test", "-mod=mod", "-count=1", "-ldflags=loading/...=-X loading/preset.version=1 -X loading/preset.built=1 -X loading/preset/dep.Version=1 -X loading/preset/dep.Unset=1", "./preset"},
		{"run", "-mod=mod", "-tags=schedtestprobe", "./program"},
	} {
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		cmd.Env = moduleEnv(cmd)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("go %s: %v\n%s", args[0], err, out)
		}
	}
	for _, flag := range []string{"-tags=schedtestprobe", "-race"} {
		cmd := exec.Command("go", "test", "-mod=mod", "-count=1", "-tags=", "-race=false", "./tags")
		cmd.Dir = dir
		cmd.Env = moduleEnv(cmd, "GOFLAGS="+flag)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("GOFLAGS=%s: %v\n%s", flag, err, out)
		}
	}
	// A binary for one system can run in an environment that names another.
	if runtime.GOOS == "plan9" || runtime.GOARCH == "386" {
		return
	}
	bin := filepath.Join(dir, "target.exe")
	build := exec.Command("go", "test", "-mod=mod", "-c", "-o", bin, "./target")
	build.Dir = dir
	build.Env = moduleEnv(build)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cmd := exec.Command(bin)
	cmd.Dir = filepath.Join(dir, "target")
	cmd.Env = moduleEnv(cmd, "GOOS=plan9", "GOARCH=386")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("GOOS=plan9 GOARCH=386: %v\n%s", err, out)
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

func (suite) method() int { return 0 }

func generic[T any]() int { return 0 }

// func1 has the name the compiler gives a function literal, without the
// enclosing function before it.
func func1() {}

// TestReplacementName rejects functions that ModelConfig.Replace cannot
// name.
func TestReplacementName(t *testing.T) {
	if got := schedtest.Replacement(func1); got != "func1" {
		t.Fatal(got)
	}
	if got := schedtest.Replacement(fixedGet); got != "fixedGet" {
		t.Fatal(got)
	}
	for name, fn := range map[string]any{
		"closure":      func() int { return 0 },
		"method value": suite{}.method,
		"generic":      generic[int],
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error(name, "accepted")
				}
			}()
			schedtest.Replacement(fn)
		}()
	}
}

// TestOverlayNotLoaded names every overlay file outside the loaded packages.
func TestOverlayNotLoaded(t *testing.T) {
	cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"b.go": nil, "a.go": nil}}
	_, err := cfg.Compile(func(s *schedtest.Scenario) {})
	if err == nil || !strings.Contains(err.Error(), "a.go, ") || !strings.HasSuffix(err.Error(), "b.go") {
		t.Fatal(err)
	}
}

func genericSetup[T any](s *schedtest.Scenario) {
	s.Go("", func(*schedtest.Actor) {})
}

type methodSetup struct{}

func (methodSetup) setup(s *schedtest.Scenario) {
	s.Go("", func(*schedtest.Actor) {})
}

// TestSetupForms checks that a setup the model cannot find by name gets an
// error that says what to pass instead.
func TestSetupForms(t *testing.T) {
	for want, setup := range map[string]func(*schedtest.Scenario){
		"generic function": genericSetup[int],
		"method value":     methodSetup{}.setup,
	} {
		_, err := schedtest.Compile(setup)
		if err == nil || !strings.Contains(err.Error(), "scenario setup is a "+want) || !strings.Contains(err.Error(), "function literal") {
			t.Errorf("%s: %v", want, err)
		}
	}
}

type setupAlias = schedtest.Scenario
type setupPointer = *setupAlias
type inputPointer = *aliasInput
type aliasInput struct{ Value int }

func (x *aliasInput) Invariant() bool { return x.Value > 0 }

func TestSetupAliases(t *testing.T) {
	if _, err := schedtest.Compile(func(s setupPointer) { s.Go("a", func(*schedtest.Actor) {}) }); err != nil {
		t.Error(err)
	}
	m, err := schedtest.CompileCase(&aliasInput{Value: 1}, func(s *setupAlias, x inputPointer) { s.Go("a", func(*schedtest.Actor) { x.Value-- }) })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "invariant") {
		t.Fatal(err)
	}
}

func TestOverlaySourceLine(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("a", func(a *schedtest.Actor) {
			a.Step("original source line")
			panic("failed")
		})
	}
	src, err := os.ReadFile("loading_test.go")
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(src), "original source line", "edited source line", 1)
	cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"loading_test.go": []byte(changed)}}
	m, err := cfg.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), `a.Step("edited source line")`) {
		t.Fatal(err)
	}
}

// TestAmbiguousScenarios keeps both literals on one line. Looking up
// either of them must still reject that line after the package is cached.
func TestAmbiguousScenarios(t *testing.T) {
	a, b := func(*schedtest.Scenario) {}, func(*schedtest.Scenario) {}
	for _, setup := range []func(*schedtest.Scenario){a, b} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), "put each scenario on its own line") {
			t.Fatalf("ambiguous setup returned %v", err)
		}
	}
}

func TestCopyAlias(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		src := alias{n: 2}
		var dst alias
		p := &dst.n
		dst = src
		src.n = 4
		s.Go("read", func(*schedtest.Actor) {
			if src.n != 4 || dst.get() != 2 || *p != 2 {
				panic("record copy changed an alias")
			}
		})
	}, schedtest.Options{})
}
