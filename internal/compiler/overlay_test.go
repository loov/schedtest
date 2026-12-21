package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// overlayModule writes a module that uses this checkout of schedtest and
// changes into it.
func overlayModule(t *testing.T, files map[string]string) {
	t.Helper()
	t.Setenv("GOFLAGS", "-mod=mod")
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	files["go.mod"] = "module example.test/overlay\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => " + root + "\n"
	for name, data := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// testOverlay prepares the overlay for the current module and runs its
// tests with it.
func testOverlay(t *testing.T) (string, error) {
	t.Helper()
	overlay, err := TestOverlay(gosource.Build{}, ".", t.TempDir(), false)
	if err != nil {
		return "", err
	}
	if overlay.Tests == "" {
		t.Fatal("no overlay")
	}
	out, err := exec.Command("go", "test", "-count=1", "-overlay="+overlay.Tests, ".").CombinedOutput()
	return string(out), err
}

const overlayBox = `package box
import "sync"
type Box struct{ mu sync.Mutex; n int }
func (b *Box) Add(n int) int {b.mu.Lock();defer b.mu.Unlock();b.n+=n;return b.n}
func (b *Box) put(){ b.mu.Lock(); defer b.mu.Unlock(); b.n++ }
`

const overlayNative = `package box
import ("testing"; "github.com/loov/schedtest")
//schedtest:native
func TestNative(t *testing.T) {
	gates := 0
	schedtest.Search(t, func(r *schedtest.Run) {
		var b Box
		r.Before = func(c schedtest.Choice){if c.Label=="Box.Add"{gates++}}
		r.Go(func(a *schedtest.Actor){ b.Add(1) })
	}, schedtest.Options{Exact:true})
	if gates == 0 { t.Fatal("native call was not wrapped") }
}
`

// TestOverlayNativeAndScenario checks that one package can use native
// wrappers and generated scenarios, even with a stale generated file on disk.
func TestOverlayNativeAndScenario(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go":         overlayBox,
		"native_test.go": overlayNative,
		"fill_test.go": `package box
import ("testing"; "github.com/loov/schedtest")
//schedtest:scenario Fill Box.put*2
func TestFill(t *testing.T){newFill().Test(t, schedtest.Options{})}
`,
		DefaultOutput: header + "\npackage box\nvar _ = stale\n",
	})
	if out, err := testOverlay(t); err != nil {
		t.Fatal(err, out)
	}
}

// TestOverlayExternalNative checks that native directives in external test
// packages are not ignored.
func TestOverlayExternalNative(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go":         overlayBox,
		"native_test.go": strings.Replace(overlayNative, "package box", "package box_test", 1),
	})
	_, err := TestOverlay(gosource.Build{}, ".", t.TempDir(), false)
	if err == nil || !strings.Contains(err.Error(), "external test") {
		t.Fatal("expected external native tests to be rejected", err)
	}
}

// TestStageNames checks that staged files never overwrite each other and that
// a destination cannot be replaced twice.
func TestStageNames(t *testing.T) {
	dir := t.TempDir()
	replace := map[string]string{}
	for _, dst := range []string{"a_test.go", "b_test.go"} {
		if err := stage(dir, dst, []byte(dst), replace); err != nil {
			t.Fatal(err)
		}
	}
	if replace["a_test.go"] == replace["b_test.go"] {
		t.Fatal("shared staged file", replace)
	}
	if err := stage(dir, "a_test.go", nil, replace); err == nil {
		t.Fatal("staged a destination twice")
	}
	if data, err := os.ReadFile(replace["a_test.go"]); err != nil || string(data) != "a_test.go" {
		t.Fatal("overwrote staged file", err)
	}
}

// rewriteNative runs the native overlay rewrite on one test file next to
// overlayBox.
func rewriteNative(test string) (string, error) {
	edits := map[string][]byte{}
	_, err := Options{rewritten: edits}.build([]input{{"box.go", []byte(overlayBox)}, {"box_test.go", []byte(test)}}, "")
	return string(edits["box_test.go"]), err
}

// TestNativeRewriteRejects checks that native calls the rewrite cannot gate
// correctly fail instead of running unscheduled.
func TestNativeRewriteRejects(t *testing.T) {
	for name, tc := range map[string]struct{ head, body, want string }{
		"nested":   {"", `func(){ b.Add(1) }()`, "nested function literals"},
		"go":       {"", `go b.Add(1)`, "go statements"},
		"dot":      {"", `b.Add(1)`, "by name"},
		"shadowed": {"", `st := 1; _ = st; b.Add(1)`, "shadowed"},
		"generic": {"type G[T any] struct{ mu sync.Mutex }\nfunc (g *G[T]) Add(){ g.mu.Lock(); g.mu.Unlock() }\n",
			`var g G[int]; g.Add()`, "non-generic"},
	} {
		t.Run(name, func(t *testing.T) {
			imp := `st "github.com/loov/schedtest"`
			if name == "dot" {
				imp = `. "github.com/loov/schedtest"`
			}
			src := "package box\nimport (\"sync\"; \"testing\"; " + imp + ")\nvar _ sync.Mutex\n" + tc.head +
				"//schedtest:native\nfunc TestX(t *testing.T) {\n\tst.Search(t, func(r *st.Run) {\n\t\tvar b Box\n\t\tr.Go(func(a *st.Actor) {\n\t\t\t" + tc.body + "\n\t\t})\n\t}, st.Options{})\n}\n"
			if name == "dot" {
				src = strings.ReplaceAll(src, "st.", "")
			}
			out, err := rewriteNative(src)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q\n%s", err, tc.want, out)
			}
		})
	}
}

// TestNativeRewriteLabels checks that a nested actor literal is rewritten and
// that the gate label does not depend on the schedtest import name.
func TestNativeRewriteLabels(t *testing.T) {
	out, err := rewriteNative(`package box
import ("testing"; sched "github.com/loov/schedtest")
type alias = Box
//schedtest:native
func TestX(t *testing.T) {
	sched.Search(t, func(r *sched.Run) {
		var b alias
		r.Go(func(a *sched.Actor) {
			r.Go(func(c *sched.Actor) { n := 1; b.Add(n) })
		})
	}, sched.Options{})
}
`)
	if err != nil || !strings.Contains(out, `c.Enter("Box.Add",func(_schedState *sched.State){`) || !strings.Contains(out, `_schedState.Add("n",n)`) {
		t.Fatal(err, out)
	}
}

// TestNativeImportNames checks that generated import names avoid package
// declarations.
func TestNativeImportNames(t *testing.T) {
	code, err := (Options{Native: "Box"}).compile("box.go", []byte(`package example
 import (ctx "context"; "sync"; "time")
 var context = 1
 type Box struct{m sync.Mutex; d time.Duration}
 func(b *Box) Wait(d time.Duration){b.m.Lock();defer b.m.Unlock();b.d=d}
 func(b *Box) Ctx(c ctx.Context){b.m.Lock();defer b.m.Unlock();_=c}
 `))
	if err != nil || !strings.Contains(string(code), `"time"`) || !strings.Contains(string(code), `context2 "context"`) {
		t.Fatal(err, string(code))
	}
}

// TestOverlayDetachedDirective checks that the overlay and the generator agree
// on which comments are directives.
func TestOverlayDetachedDirective(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go": overlayBox,
		"box_test.go": `package box
import "github.com/loov/schedtest"
//schedtest:scenario

func Fill(s *schedtest.Scenario) {}
`,
	})
	_, err := TestOverlay(gosource.Build{}, ".", t.TempDir(), false)
	if err == nil || !strings.Contains(err.Error(), "box_test.go:3:1: //schedtest:scenario must be in the doc comment") {
		t.Fatal("expected a detached directive error", err)
	}
}

// TestExternalTestDirectiveScan checks that the overlay and the generator
// read external test files alike: a directive in a string literal does not
// count, and a detached one is rejected.
func TestExternalTestDirectiveScan(t *testing.T) {
	const scenario = "package box\nimport (\"testing\"; \"github.com/loov/schedtest\")\n//schedtest:scenario Fill Box.put*2\nfunc TestFill(t *testing.T){ newFill().Test(t, schedtest.Options{}) }\n"
	for _, tt := range []struct{ internal, xtest, want string }{
		{scenario, "package box_test\nconst doc = `\n//schedtest:scenario Q Box.put\n`\n", ""},
		{scenario, "package box_test\n//schedtest:scenario\n\nfunc Fill() {}\n", "external test"},
		{"package box\n", "package box_test\n//schedtest:scenario\n\nfunc Fill() {}\n", "external test"},
	} {
		overlayModule(t, map[string]string{"box.go": overlayBox, "box_test.go": tt.internal, "doc_test.go": tt.xtest})
		_, overlayErr := TestOverlay(gosource.Build{}, ".", t.TempDir(), false)
		genErr := (Options{Tests: true}).Generate(".", DefaultOutput)
		for _, err := range []error{overlayErr, genErr} {
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("%q: %v", tt.xtest, err)
			}
		}
	}
}

// TestOverlayPackageDirectives checks that a scenario declared in a
// non-test file is generated for the test build.
func TestOverlayPackageDirectives(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go": overlayBox + "\n//schedtest:scenario Fill Box.put*2\n",
		"box_test.go": `package box
import ("testing"; "github.com/loov/schedtest")
func TestFill(t *testing.T){ newFill().Test(t, schedtest.Options{}) }
`,
	})
	if out, err := testOverlay(t); err != nil {
		t.Fatal(err, out)
	}
}

// TestOverlayTrackedSymmetry runs a generated plan whose interchangeable
// actors write an index-tracked array, with rollback audit and symmetry.
func TestOverlayTrackedSymmetry(t *testing.T) {
	overlayModule(t, map[string]string{
		"write_test.go": `package write
import ("testing"; "github.com/loov/schedtest")
//schedtest:scenario
func Write(s *schedtest.Scenario){
	var table [129]int
	var marker string
	s.Group("write",3,func(a *schedtest.Actor){
		i:=a.Choose("slot",3)
		a.Step("update")
		table[i]++
		a.Step("flag")
		marker="done"
	})
	s.Invariant(func()bool{return marker==""||table[0]+table[1]+table[2]>0})
}
func TestWrite(t *testing.T){
	full := newWrite().Test(t, schedtest.Options{Compact:true, Audit:true})
	sym := newWrite().Test(t, schedtest.Options{Compact:true, Audit:true, Symmetry:true})
	if sym.States >= full.States { t.Fatalf("symmetry kept %d of %d states", sym.States, full.States) }
}
`,
	})
	out, err := testOverlay(t)
	if err != nil {
		t.Fatal(err, out)
	}
	if strings.Contains(out, "no test files") {
		t.Fatal(out)
	}
	src, err := os.ReadFile("write_test.go")
	if err != nil {
		t.Fatal(err)
	}
	code, err := (Options{Tests: true}).compile("write_test.go", src)
	for _, part := range []string{"TrackArray", "ApplyTracked", "plan.Canonical"} {
		if err != nil || !strings.Contains(string(code), part) {
			t.Fatal("generated plan lacks", part, err)
		}
	}
}
