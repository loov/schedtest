package schedtest_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Run real go test commands to exercise the outer result cache. The
// compiled binary cache has its own key and cannot catch a stale pass.
func TestChildBuildDependencies(t *testing.T) {
	for _, mode := range []string{"off", "invalid", "package", "manifest", "variant", "run-variant", "sibling", "package-sibling", "sibling-add", "empty-embed", "embed", "assembly"} {
		t.Run(mode, func(t *testing.T) {
			dir := docModule(t)
			cache := t.TempDir()
			if mode == "off" || mode == "invalid" {
				cache = mode
			}
			write := func(name, code string) {
				t.Helper()
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(code), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write("example_test.go", `package example
import ("testing"; "github.com/loov/schedtest")
var n=1
func TestValue(t *testing.T){ schedtest.Run(t,func(t *testing.T){
 if n!=1 { t.Fatalf("got %d",n) }
})}
`)
			// Keep the checkout within the module root seen by go test.
			// An unrelated outside replacement would make every test
			// uncacheable, masking missing logs for overlays and embeds.
			root, err := filepath.Abs(".")
			if err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(dir, "schedtest")
			linked := os.Symlink(root, link) == nil
			if linked {
				mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
				if err != nil {
					t.Fatal(err)
				}
				write("go.mod", strings.Replace(string(mod), strconv.Quote(root), "./schedtest", 1))
			}
			const tagged = "//go:build schedtest_ssa\n\npackage example\n"
			write("child_test.go", tagged+"func init(){n=1}\n")
			file, change := "child_test.go", tagged+"func init(){n=2}\n"
			goFlags := "-mod=mod"
			switch mode {
			case "manifest":
				write("host_test.go", packageHost)
				file = "flags/manifest.json"
				goFlags += " " + strconv.Quote("-overlay="+filepath.Join(dir, file))
				manifest := func(name string) string {
					repl := map[string]string{filepath.Join(dir, "child_test.go"): filepath.Join(dir, "flags", name)}
					data, err := json.Marshal(map[string]any{"Replace": repl})
					if err != nil {
						t.Fatal(err)
					}
					return string(data)
				}
				write("flags/pass", tagged+"func init(){n=1}\n")
				write("flags/fail", change)
				write(file, manifest("pass"))
				change = manifest("fail")
			case "package":
				write("host_test.go", packageHost)
			case "run-variant":
				write("child_test.go", tagged)
				write("lib/count.go", "package lib\nfunc Count()int{return 1}\n")
				write("other/deep/count.go", "package deep\nfunc Count()int{return 2}\n")
				write("example_test.go", `package example
import ("testing"; "github.com/loov/schedtest"; "doccheck/lib")
func setup(s *schedtest.Scenario) { s.Go("actor",func(a *schedtest.Actor){ if lib.Count()!=2 {panic("stale")} }) }
func TestInput(t *testing.T) {
 cfg:=schedtest.ModelConfig{Overlay:map[string][]byte{"lib/count.go":[]byte("package lib\nimport \"doccheck/other/deep\"\nfunc Count()int{return deep.Count()}")}}
 schedtest.RunWithVariants(t,[]schedtest.ModelConfig{cfg},func(t *testing.T){cfg.Check(t,setup,schedtest.Options{})})
}
`)
				file, change = "other/deep/new.go", "package deep\nvar _=broken\n"
			case "sibling", "package-sibling", "sibling-add":
				if mode == "package-sibling" {
					write("host_test.go", packageHost)
				}
				sibling := t.TempDir()
				rel, err := filepath.Rel(dir, sibling)
				if err != nil {
					t.Fatal(err)
				}
				mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
				if err != nil {
					t.Fatal(err)
				}
				write("go.mod", string(mod)+"\nrequire sibling v0.0.0\nreplace sibling => "+filepath.ToSlash(rel)+"\n")
				write(filepath.Join(rel, "go.mod"), "module sibling\ngo 1.26\n")
				file = filepath.Join(rel, "count.go")
				write(file, "package sibling\nfunc N()int{return 1}\n")
				change = "package sibling\nfunc N()int{return 2}\n"
				write("child_test.go", tagged+"import \"sibling\"\nfunc init(){n=sibling.N()}\n")
				if mode == "sibling-add" {
					write("host_test.go", "package example\nimport _ \"sibling\"\n")
					write(file, "package sibling\nvar n = 1\nfunc N()int{return n}\n")
					file, change = filepath.Join(rel, "extra.go"), "//go:build schedtest_ssa\n\npackage sibling\nfunc init(){ n=2 }\n"
				}
			case "empty-embed":
				write("child_test.go", tagged+"import \"doccheck/lib\"\nfunc init(){n=lib.N()}\n")
				write("lib/lib.go", `package lib
import "embed"
//go:embed assets
var f embed.FS
func N()int { e,_:=f.ReadDir("assets");return len(e) }
`)
				write("lib/assets/one", "one")
				if err := os.MkdirAll(filepath.Join(dir, "lib/assets/deep/sub"), 0700); err != nil {
					t.Fatal(err)
				}
				file, change = "lib/assets/deep/sub/new", "two"
			case "variant":
				// Without a filename in the setup directory, the build
				// cache cannot resolve this relative overlay. Go still
				// needs to notice changes to child-only sources.
				write("host_test.go", `//go:build !schedtest_ssa

package example
import ("testing"; "github.com/loov/schedtest")
func TestMain(*testing.M) {
 cfg:=schedtest.ModelConfig{Overlay:map[string][]byte{"lib/count.go":[]byte("package lib\nfunc Count()int{return 3}\n")}}
 schedtest.CompiledTestMain([]schedtest.TestVariant{{Owner:setup,Config:cfg}})
}
`)
				write("setup_test.go", `package example
import ("github.com/loov/schedtest"; "doccheck/lib")
func setup(s *schedtest.Scenario) {
 s.Go("actor",func(*schedtest.Actor){if lib.Count()!=3{panic("bad")}})
}
`)
				write("lib/count.go", "package lib\nfunc Count()int{return 1}\n")
			case "embed", "assembly", "off", "invalid":
				write("child_test.go", tagged+`import "doccheck/lib"
func init(){n=lib.N()}
`)
				if mode == "off" || mode == "invalid" {
					write("lib/lib.go", "package lib\nfunc N()int{return 1}\n")
					file, change = "lib/lib.go", "package lib\nfunc N()int{return 2}\n"
				} else if mode == "embed" {
					write("lib/lib.go", `package lib
import "embed"
//go:embed assets/*
var f embed.FS
func N()int { e,_:=f.ReadDir("assets/sub");return len(e) }
`)
					write("lib/assets/sub/old", "one")
					file, change = "lib/assets/sub/new", "two"
				} else {
					if runtime.GOARCH != "amd64" {
						t.Skip("amd64 fixture")
					}
					write("lib/lib.go", "package lib\nfunc N()int\n")
					const asm = `#include "textflag.h"
TEXT ·N(SB),NOSPLIT,$0-8
 MOVQ $1, ret+0(FP)
 RET
`
					file, change = "lib/lib.s", strings.Replace(asm, "$1", "$2", 1)
					write(file, asm)
				}
			}
			// Go ignores result caching for newly written files.
			then := time.Now().Add(-time.Minute)
			if err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.Type()&os.ModeSymlink != 0 {
					return nil
				}
				return os.Chtimes(path, then, then)
			}); err != nil {
				t.Fatal(err)
			}
			run := func(flags ...string) (string, error) {
				args := append([]string{"test"}, flags...)
				cmd := exec.CommandContext(t.Context(), "go", append(args, ".")...)
				cmd.Dir = dir
				cmd.Env = append(cmd.Environ(), "GOFLAGS="+goFlags, "GOPROXY=off", "GOWORK=off", "SCHEDTEST_SSA_CACHE="+cache)
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			if mode == "package" {
				if out, err := run("-list", "^TestValue$"); err != nil || !strings.Contains(out, "TestValue") {
					t.Fatal("listing compiled tests", err, out)
				}
			}
			if out, err := run(); err != nil {
				t.Fatal(err, out)
			}
			if linked && (mode == "package" || mode == "manifest") {
				if out, err := run(); err != nil || !strings.Contains(out, "(cached)") {
					t.Fatal("complete graph was not cached", err, out)
				}
			}
			if mode == "variant" {
				// A partial graph can miss dependencies used only by
				// the edit. The driver must skip the result cache.
				if out, err := run(); err != nil || strings.Contains(out, "(cached)") {
					t.Fatal("cached incomplete variant graph", err, out)
				}
			}
			write(file, change)
			want := "got 2"
			if mode == "run-variant" {
				want = "broken"
			}
			if out, err := run(); err == nil || !strings.Contains(out, want) {
				t.Fatal("stale test result", err, out)
			}
		})
	}
}

// Two tests in one package may request the same variants under different
// build settings. Each compiled child must see its parent's overlay.
func TestChildBuildEnvironment(t *testing.T) {
	dir := docModule(t)
	write := func(name, code string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	base := write("value.go", "package example\nconst value=\"default\"\n")
	for _, name := range []string{"a", "b"} {
		replacement := write(name+".txt", "package example\nconst value=\""+name+"\"\n")
		data, err := json.Marshal(map[string]any{"Replace": map[string]string{base: replacement}})
		if err != nil {
			t.Fatal(err)
		}
		write(name+".json", string(data))
	}
	write("example_test.go", `package example
import ("testing"; "path/filepath"; "github.com/loov/schedtest")
func probe(t *testing.T, name string) {
 path, err:=filepath.Abs(name+".json")
 if err!=nil { t.Fatal(err) }
 t.Setenv("GOFLAGS","-mod=mod \"-overlay="+path+"\"")
 schedtest.Run(t,func(t *testing.T){if value!=name { t.Errorf("got %s, want %s",value,name) }})
}
func TestA(t *testing.T){probe(t,"a")}
func TestB(t *testing.T){probe(t,"b")}
`)
	if out, err := goTest(dir, "."); err != nil {
		t.Fatal(err, out)
	}
}

// The private child tag selects the harness. A managed frame must load
// the same scenario and imports as the snapshot built by the host.
func TestChildAnalysisTags(t *testing.T) {
	dir := docModule(t)
	if err := os.Mkdir(filepath.Join(dir, "dep"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"host_test.go": packageHost,
		"value.go":     "//go:build extra && !schedtest_ssa\n\npackage example\nconst base=1\n",
		"child.go":     "//go:build extra && schedtest_ssa\n\npackage example\nconst base=2\n",
		"dep/value.go": "//go:build extra && !schedtest_ssa\n\npackage dep\nconst Count=1\n",
		"dep/child.go": "//go:build extra && schedtest_ssa\n\npackage dep\nconst Count=3\n",
		"value_test.go": `package example
import ("testing"; "github.com/loov/schedtest"; "doccheck/dep")
func setup(s *schedtest.Scenario) {
 s.Go("actor",func(a *schedtest.Actor){ a.Choose("pick",base+dep.Count) })
}
func TestValue(t *testing.T){
 for _,limit:=range []int{0,10000}{
  cfg:=schedtest.ModelConfig{MaxInstructions:limit}
  if got:=cfg.Check(t,setup,schedtest.Options{});got.Runs!=2{ t.Fatalf("limit %d: %d paths",limit,got.Runs) }
 }
}
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := goTest(dir, "-tags=extra", "."); err != nil {
		t.Fatal(err, out)
	}
}
