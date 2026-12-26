package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// TestOverlayDefaultBesideCustom checks what the overlay does with a default
// output when other generated files hold plans too. Each package has a
// scenario in a.go and one in b.go, and its tests call newA and newB.
func TestOverlayDefaultBesideCustom(t *testing.T) {
	source := func(name, body string) string {
		return strings.NewReplacer("NAME", name, "BODY", body).Replace(`package box
import "sync"
type BoxNAME struct{ mu sync.Mutex; n int }
func (b *BoxNAME) put(){ b.mu.Lock(); defer b.mu.Unlock(); BODY }
//schedtest:scenario NAME BoxNAME.put*2
`)
	}
	test := func(name string) string {
		return strings.ReplaceAll(`package box
import ("testing"; "github.com/loov/schedtest")
func TestNAME(t *testing.T){ newNAME().Test(t, schedtest.Options{}) }
`, "NAME", name)
	}
	type step func(t *testing.T)
	generate := func(opts Options, in, out string) step {
		return func(t *testing.T) {
			t.Helper()
			if err := opts.Generate(in, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	write := func(name, data string) step {
		return func(t *testing.T) {
			t.Helper()
			if err := os.WriteFile(name, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	edit := func(name, old, new string) step {
		return func(t *testing.T) {
			t.Helper()
			data, err := os.ReadFile(name)
			if err != nil || !strings.Contains(string(data), old) {
				t.Fatalf("no %q in %s: %v", old, name, err)
			}
			write(name, strings.Replace(string(data), old, new, 1))(t)
		}
	}
	plans := Options{Tests: true}
	current := []step{generate(plans, "a.go", DefaultOutput), generate(plans, "b.go", "more_test.go")}
	for _, tt := range []struct {
		name     string
		steps    []step
		outdated string
		removed  bool
	}{
		{name: "current", steps: current},
		{name: "several outputs", steps: append(current, write("c.go", source("C", "b.n++")), write("c_test.go", test("C")), generate(plans, "c.go", "third_test.go"))},
		{name: "outdated custom", steps: append(current, edit("b.go", "b.n++", "b.n--")), outdated: "more_test.go"},
		{name: "outdated default that the tests need", steps: append(current, edit("a.go", "b.n++", "b.n--")), outdated: DefaultOutput},
		{name: "moved to a custom output", steps: []step{
			write("b.go", "package box\n"), write("b_test.go", "package box\n"), generate(plans, "a.go", DefaultOutput),
			func(t *testing.T) {
				if err := os.Rename(DefaultOutput, "old"); err != nil {
					t.Fatal(err)
				}
			},
			generate(plans, ".", "more_test.go"),
			func(t *testing.T) {
				if err := os.Rename("old", DefaultOutput); err != nil {
					t.Fatal(err)
				}
			},
			edit(DefaultOutput, "package box\n", "package box\n\n// old\n"),
		}, removed: true},
		{name: "outdated default that nothing needs", steps: append(current,
			edit("a.go", "//schedtest:scenario A BoxA.put*2\n", ""), edit("a_test.go", "newA().Test(t, schedtest.Options{})", "_ = schedtest.Options{}")), removed: true},
		{name: "encoders in the default", steps: []step{
			write("b.go", "package box\n"), write("b_test.go", "package box\nvar _ = encodeBoxA\n"),
			generate(Options{State: "BoxA", Omit: "mu"}, "a.go", DefaultOutput), generate(plans, "a.go", "more_test.go")}},
		{name: "custom output of another build", steps: append(current, edit("more_test.go", "\n\npackage box", "\n\n//go:build other\n\npackage box"),
			write("b.go", "package box\n"), write("b_test.go", "package box\n"))},
		{name: "native wrappers", steps: append(current, write("n_test.go", `package box
import ("testing"; "github.com/loov/schedtest")
//schedtest:native
func TestNative(t *testing.T) {
	schedtest.Test(t, func(s *schedtest.Scenario) {
		b := new(BoxA)
		s.Go("put", func(a *schedtest.Actor) { b.put() })
	}, schedtest.Options{})
}
`))},
		{name: "constrained source", steps: []step{
			write("a.go", "//go:build !other\n\n"+source("A", "b.n++")), write("a_test.go", "//go:build !other\n\n"+test("A")),
			generate(plans, "a.go", DefaultOutput), generate(plans, "b.go", "more_test.go")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			overlayModule(t, map[string]string{
				"a.go": source("A", "b.n++"), "b.go": source("B", "b.n++"),
				"a_test.go": test("A"), "b_test.go": test("B"),
			})
			for _, step := range tt.steps {
				step(t)
			}
			o, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), false)
			if err != nil {
				t.Fatal(err)
			}
			for path := range o.Outdated {
				if filepath.Base(path) != tt.outdated {
					t.Errorf("%s is out of date", path)
				}
			}
			if tt.outdated != "" && len(o.Outdated) == 0 {
				t.Errorf("%s is not out of date", tt.outdated)
			}
			replaced := ""
			if o.Tests != "" {
				data, err := os.ReadFile(o.Tests)
				if err != nil {
					t.Fatal(err)
				}
				replaced = string(data)
			}
			if removed := strings.Contains(replaced, DefaultOutput+`":""`); removed != tt.removed {
				t.Errorf("removed the default output: %v, want %v", removed, tt.removed)
			}
			if out, err := exec.Command("go", "test", "-count=1", "-overlay="+o.Tests, ".").CombinedOutput(); err != nil {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
}
