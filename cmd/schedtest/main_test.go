package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkflow(t *testing.T) {
	root, _ := filepath.Abs("../..")
	dir := t.TempDir()
	t.Chdir(dir)
	for file, body := range map[string]string{
		"go.mod": "module example.test/cli\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => " + root + "\n",
		"model_test.go": `package example
 import("testing";"github.com/loov/schedtest";"github.com/loov/schedtest/examples/race")
 func TestLost(t *testing.T){schedtest.Test(t,race.NewOverwrite())}
 func TestPanics(t *testing.T){schedtest.Test(t,func(s *schedtest.Scenario){s.Go("boom",func(a *schedtest.Actor){a.Step("panic");panic("broken")})})}
 func TestOther(t *testing.T){schedtest.Test(t,race.NewCounter())}`,
	} {
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := run([]string{"explore", "-run", "TestLost", "."}); err == nil {
		t.Fatal("expected test failure")
	}
	data, err := os.ReadFile("failure.json")
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ Schedule, Test string }
	if json.Unmarshal(data, &result) != nil || result.Schedule != "1,0" || result.Test != "TestLost" {
		t.Fatal(string(data))
	}
	for _, mode := range []string{"replay", "minimize"} {
		if err := run([]string{mode, "failure.json"}); err == nil {
			t.Fatal("expected test failure")
		}
	}
	for _, args := range [][]string{{"explore", "-out", "panic.json", "-run", "TestPanics", "."}, {"minimize", "-out", "panic-min.json", "panic.json"}} {
		if err := run(args); err == nil {
			t.Fatal("expected panic")
		}
	}
	if _, err := os.Stat("panic-min.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("minimized.json"); err != nil {
		t.Fatal(err)
	}
}
