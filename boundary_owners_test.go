package schedtest_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeOwnerTest(t *testing.T, dir, owner, example string) {
	t.Helper()
	for file, code := range map[string]string{
		"host_test.go": `//go:build !schedtest_ssa

package example
import("testing"; "github.com/loov/schedtest")
func TestMain(*testing.M){
 schedtest.CompiledTestMain([]schedtest.TestVariant{{Owner:owner, Config:cfg}})
}
`,
		"example_test.go": `package example
import("testing";"doccheck/redirect"; "github.com/loov/schedtest")
var owner=` + owner + `
var cfg=schedtest.ModelConfig{FreshGlobals:true}
` + example,
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestVariantOwnerAcrossCheckouts(t *testing.T) {
	t.Setenv("SCHEDTEST_SSA_CACHE", "off")
	for range 2 {
		dir := docModule(t)
		if err := os.CopyFS(filepath.Join(dir, "redirect"), os.DirFS("internal/compiler/testdata/linepaths/redirect")); err != nil {
			t.Fatal(err)
		}
		writeOwnerTest(t, dir, "redirect.Imported", `
func TestImport(t *testing.T){
 if stats:=cfg.Check(t,redirect.Imported,schedtest.Options{});stats.Runs!=5{t.Fatal(stats)}
}
`)
		if out, err := goTest(dir, "-trimpath", "."); err != nil {
			t.Error(err, out)
		}
	}
}

func TestVariantOwnerCollision(t *testing.T) {
	t.Setenv("SCHEDTEST_SSA_CACHE", "off")
	dir := docModule(t)
	if err := os.Mkdir(filepath.Join(dir, "redirect"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "redirect", "setup.go"), []byte(`package redirect
import "github.com/loov/schedtest"
func Wrap()func(*schedtest.Scenario) {
//line ../physical.go:55:1
 return func(s *schedtest.Scenario){s.Go("second",func(a *schedtest.Actor){a.Choose("pick",5)})}
}
`), 0600); err != nil {
		t.Fatal(err)
	}
	writeOwnerTest(t, dir, "Wrap", `
//go:noinline
func Wrap()func(*schedtest.Scenario) {
 if !cfg.FreshGlobals { panic("not fresh") }
//line physical.go:55:1
 return func(s *schedtest.Scenario){s.Go("first",func(a *schedtest.Actor){a.Choose("pick",2)})}
}
func TestImport(t *testing.T) {
 for _,c:=range []schedtest.ModelConfig{{},cfg}{
  for _,fn:=range []func(*schedtest.Scenario){Wrap(),redirect.Wrap()}{
   if _,err:=c.Compile(fn);err==nil{t.Error("accepted ambiguous site")}else{t.Log(err)}
  }
 }
}
`)
	if out, err := goTest(dir, "-v", "."); err != nil || strings.Count(out, "put each scenario on its own line") != 4 {
		t.Error(err, out)
	}
}
