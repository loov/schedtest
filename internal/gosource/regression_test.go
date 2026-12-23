package gosource

import (
	"strings"
	"testing"
)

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

// TestRegressionShadowed rejects a target that the generated file declares
// itself, and accepts one whose local namesake comes later.
func TestRegressionShadowed(t *testing.T) {
	for _, tc := range []struct {
		target, body string
		ok           bool
	}{
		{"setup", "setup(t)", true},
		{"m", "m := run(m)\n_ = m", true},
		{"t", "run(t)", false},
		{"cfg", "cfg := 1\nrun(cfg)", false},
		{"schedtest", "schedtest()", false},
		{"testing", "testing()", false},
		{"linear", "linear()", false},
		{"TestReplay", "TestReplay()", false},
	} {
		r := Regression{Package: "p", Test: "TestReplay", Target: tc.target, Import: "github.com/loov/schedtest/linear", Body: tc.body}
		if err := r.WriteBody(new(strings.Builder)); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.target, err)
		}
	}
	r := Regression{Package: "p", Test: "TestReplay", Target: "opts", Body: "opts := 1\nrun(t, opts)"}
	if err := r.WriteBody(new(strings.Builder)); err == nil {
		t.Error("accepted opts")
	}
	r = Regression{Package: "p", Test: "TestReplay", Target: "setup", Names: []string{"t"}, Body: "setup(t(1))"}
	if err := r.WriteBody(new(strings.Builder)); err == nil {
		t.Error("accepted a shadowed type")
	}
}

func TestRegressionSelfImport(t *testing.T) {
	for _, r := range []Regression{
		{Package: "schedtest", Test: "TestX", Target: "plan"},
		{Package: "linear", Test: "TestX", Target: "plan", Import: "github.com/loov/schedtest/linear"},
	} {
		if err := r.WriteBody(new(strings.Builder)); err == nil {
			t.Errorf("accepted self-import in %s", r.Package)
		}
	}
}
