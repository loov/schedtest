package gosource

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// TestRegressionWrite checks the generated test and its replay bound.
func TestRegressionWrite(t *testing.T) {
	r := Regression{Package: "p", Test: "TestReplay", Target: "setup", Body: "_ = opts"}
	for steps, want := range map[int]string{3: "MaxSteps: 1000", 2000: "MaxSteps: 2000"} {
		var b strings.Builder
		if err := r.Write(&b, "0.1", steps); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), want) || !strings.Contains(b.String(), `Schedule: "0.1"`) {
			t.Fatal(b.String())
		}
		if _, err := parser.ParseFile(token.NewFileSet(), "", b.String(), 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Write(new(strings.Builder), "", 1); err == nil {
		t.Fatal("accepted an empty schedule")
	}
}

// TestRegressionNames rejects names that would not compile or run as a test.
func TestRegressionNames(t *testing.T) {
	valid := Regression{Package: "p", Test: "TestReplay", Target: "setup"}
	for _, r := range []Regression{
		{Package: "", Test: valid.Test, Target: valid.Target},
		{Package: "_", Test: valid.Test, Target: valid.Target},
		{Package: "p q", Test: valid.Test, Target: valid.Target},
		{Package: valid.Package, Test: "Replay", Target: valid.Target},
		{Package: valid.Package, Test: "Testreplay", Target: valid.Target},
		{Package: valid.Package, Test: valid.Test, Target: "func"},
	} {
		if err := r.WriteBody(new(strings.Builder)); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	if err := (Regression{Package: "p", Test: "Test", Target: "s", Import: "example.com/x"}).WriteBody(new(strings.Builder)); err != nil {
		t.Fatal(err)
	}
}
