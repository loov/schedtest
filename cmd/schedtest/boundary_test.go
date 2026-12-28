package main

import (
	"path/filepath"
	"testing"
)

// The CLI must receive the failure from the compiled child, even
// though the parent consumed the request when it started.
func TestCompiledBoundaryReplay(t *testing.T) {
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	module(t, "boundary", map[string]string{
		"scenario_test.go": `package example
import (
	"testing"
	st "github.com/loov/schedtest"
)
func fail(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		if a.Choose("pick",2)==1 { a.Fatal("chosen") }
	})
}
func TestRun(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		t.Run("case",func(t *testing.T){ st.Check(t,fail,st.Options{}) })
	})
}
`,
	})
	if err := run([]string{"explore", "-overlay=false", "."}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	want := load(t, "failure.json")
	if want.Test != "TestRun/case" || want.Package != "example.test/boundary" || want.Schedule != "0,0.1" {
		t.Fatal(want)
	}
	for _, mode := range []string{"replay", "minimize"} {
		path := filepath.Join(t.TempDir(), mode+".json")
		if err := run([]string{mode, "-overlay=false", "-out", path, "failure.json"}); exitCode(err) != 1 {
			t.Fatal(mode, err)
		}
		if got := load(t, path); got != want {
			t.Fatal(mode, got, want)
		}
	}
}
