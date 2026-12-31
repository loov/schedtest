package schedtest_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run separate go commands so the in-process sync.Once cannot hide a
// stale package binary. Change each input without changing its size.
func TestBoundaryCache(t *testing.T) {
	dir := docModule(t)
	cache := t.TempDir()
	t.Setenv("SCHEDTEST_SSA_CACHE", cache)
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "dep"), 0700); err != nil {
		t.Fatal(err)
	}
	write("dep/dep.go", "package dep\nconst N = 2\n")
	const src = `package example
import (
	"testing"
	"os"
	"strconv"
	"doccheck/dep"
	"github.com/loov/schedtest"
)
var version string

func TestCount(t *testing.T) {
	schedtest.Run(t,func(t *testing.T) {
		stats:=schedtest.Check(t,func(s *schedtest.Scenario) {
			s.Go("count",func(a *schedtest.Actor){a.Choose("n",dep.N+1)})
		},schedtest.Options{})
		if version+strconv.Itoa(stats.Runs)!=os.Getenv("WANT") { t.Fatalf("got %s%d",version,stats.Runs) }
	})
}
`
	write("count_test.go", src)
	const child = "//go:build schedtest_ssa\n\npackage example\nfunc init(){ version = "
	write("version_test.go", child+"\"A\" }\n")
	run := func(want string, hit bool, flags ...string) {
		t.Helper()
		t.Setenv("WANT", want)
		out, err := goTest(dir, append(flags, "-v", ".")...)
		if err != nil || strings.Contains(out, "schedtest: reusing compiled tests") != hit || strings.Contains(out, "schedtest: building compiled tests") == hit {
			t.Fatalf("want %s, cache hit %v: %v\n%s", want, hit, err, out)
		}
	}
	run("A3", false)
	run("A3", true)
	write("count_test.go", strings.Replace(src, "dep.N+1", "dep.N+2", 1))
	run("A4", false)
	write("dep/dep.go", "package dep\nconst N = 3\n")
	run("A5", false)
	// A cached pass from the outer go test could hide a change to an
	// input absent from its own executable. Leave WANT and the parent
	// sources alone. Age the inputs past Go's recent-write cutoff.
	then := time.Now().Add(-time.Minute)
	for _, name := range []string{"count_test.go", "version_test.go", "dep/dep.go"} {
		if err := os.Chtimes(filepath.Join(dir, name), then, then); err != nil {
			t.Fatal(err)
		}
	}
	cached := func() ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), "go", "test", "-v", ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
		return cmd.CombinedOutput()
	}
	if out, err := cached(); err != nil || !strings.Contains(string(out), "schedtest: reusing compiled tests") {
		t.Fatalf("prime result cache: %v\n%s", err, out)
	}
	write("version_test.go", child+"\"B\" }\n")
	if out, err := cached(); err == nil || !strings.Contains(string(out), "got B5") {
		t.Fatalf("stale test result: %v\n%s", err, out)
	}
	run("B5", true)
	write("z_tag_test.go", "//go:build extra && schedtest_ssa\n\npackage example\nfunc init(){ version += \"X\" }\n")
	run("B5", true)
	run("BX5", false, "-tags=extra")
	run("BX5", true, "-tags=extra")
	t.Setenv("SCHEDTEST_SSA_CACHE", "off")
	run("BX5", false, "-tags=extra")
}

// The host has no import of dep. Restaging the same variant must hit
// the cache, but a change to dep must rebuild the modeled machine.
func TestVariantCache(t *testing.T) {
	dir := docModule(t)
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "dep"), 0700); err != nil {
		t.Fatal(err)
	}
	write("dep/value.go", "package dep\nconst Value=3\n")
	write("count.go", "package example\nfunc count() int {return 2}\n")
	write("example_test.go", `package example
import (
    "os"
    "strconv"
    "testing"
    "github.com/loov/schedtest"
)
func setup(s *schedtest.Scenario) {
    s.Go("actor",func(a *schedtest.Actor){ a.Choose("pick",count()) })
}
func three() int {return 3}
func TestVariant(t *testing.T){
    cfg:=schedtest.ModelConfig{Overlay:map[string][]byte{"count.go":[]byte(os.Getenv("SOURCE"))}}
    alt:=schedtest.ModelConfig{Replace:map[string]string{"example.count":"three"}}
    configs:=[]schedtest.ModelConfig{cfg,alt}
    if os.Getenv("REVERSE")=="1"{configs=[]schedtest.ModelConfig{alt,cfg,alt}}
    schedtest.RunWithVariants(t,configs,func(t *testing.T){
        if got:=cfg.Check(t,setup,schedtest.Options{});strconv.Itoa(got.Runs)!=os.Getenv("WANT"){t.Fatal(got)}
        if got:=alt.Check(t,setup,schedtest.Options{});got.Runs!=3{t.Fatal(got)}
    })
}
`)
	run := func(delta, want string, hit bool) {
		t.Helper()
		t.Setenv("SOURCE", "package example\nimport \"doccheck/dep\"\nfunc count() int {return dep.Value+"+delta+"}\n")
		t.Setenv("WANT", want)
		out, err := goTest(dir, "-trimpath", "-v", ".")
		if err != nil || strings.Contains(out, "schedtest: reusing compiled tests") != hit || strings.Contains(out, "schedtest: building compiled tests") == hit {
			t.Fatalf("want %s, hit %v: %v\n%s", want, hit, err, out)
		}
	}
	run("1", "4", false)
	t.Setenv("REVERSE", "1")
	run("1", "4", true)
	run("2", "5", false)
	run("1", "4", true)
	write("dep/value.go", "package dep\nconst Value=5\n")
	run("1", "6", false)
	run("1", "6", true)
}

// A dependency and the host can both have a setup at setup.go:3.
// The dependency's tests must stay out of the scenario and a dependency
// introduced only by an overlay must invalidate the child binary.
func TestImportedSetup(t *testing.T) {
	dir := docModule(t)
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	for _, sub := range []string{"dep", "lib"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const setup = `import "github.com/loov/schedtest"
func Setup(s *schedtest.Scenario) {
 s.Go("actor", func(a *schedtest.Actor){a.Choose("pick",count())})
}
`
	write("setup.go", "package example\n"+setup+"func count() int {return 2}\n")
	write("lib/setup.go", "package lib\n"+setup)
	write("lib/libcount.go", "package lib\nfunc count() int {return 3}\n")
	write("lib/ignore_test.go", "package lib\nvar _ = missing\n")
	write("dep/dep.go", "package dep\nconst N=4\n")
	write("example_test.go", `package example
import (
 "os"
 "strconv"
 "testing"
 "doccheck/lib"
 "github.com/loov/schedtest"
)
func TestImport(t *testing.T){
 cfg:=schedtest.ModelConfig{Overlay:map[string][]byte{"./libcount.go":[]byte("package lib\nimport \"doccheck/dep\"\nfunc count() int {return dep.N}\n")}}
 shared:=cfg
 shared.SharedMemory=true
 schedtest.RunWithVariants(t,[]schedtest.ModelConfig{cfg,shared},func(t *testing.T){
    if got:=schedtest.Check(t,Setup,schedtest.Options{});got.Runs!=2 {t.Fatal(got)}
    if got:=schedtest.Check(t,lib.Setup,schedtest.Options{});got.Runs!=3 {t.Fatal(got)}
    for _,c:=range []schedtest.ModelConfig{cfg,shared}{
      if got:=c.Check(t,lib.Setup,schedtest.Options{});strconv.Itoa(got.Runs)!=os.Getenv("WANT"){t.Fatal(got)}
    }
    if _,err:=cfg.Compile(Setup);err==nil{t.Fatal("applied dependency edit to a local setup")}
 })
}
`)
	run := func(want string, hit bool, flags ...string) {
		t.Helper()
		t.Setenv("WANT", want)
		out, err := goTest(dir, append(flags, "-v", ".")...)
		if err != nil || strings.Contains(out, "schedtest: reusing compiled tests") != hit {
			t.Fatalf("want %s, hit %v: %v\n%s", want, hit, err, out)
		}
	}
	run("4", false)
	run("4", true)
	write("dep/dep.go", "package dep\nconst N=5\n")
	run("5", false)
	run("5", false, "-trimpath")
}

// No named setup can bring this dependency into the compiled child.
// The factory literal moves when its file is overlaid.
func TestImportedLiterals(t *testing.T) {
	dir := docModule(t)
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	const lib = `package lib
import (
 "testing"
 "github.com/loov/schedtest"
)
func New() func(*schedtest.Scenario) {
 var optional *testing.T
 return func(s *schedtest.Scenario) {
  s.Go("actor",func(a *schedtest.Actor){if optional!=nil {a.Fatal("non-nil")};a.Choose("pick",2)})
 }
}
var Case = func(s *schedtest.Scenario,n *int) {
 s.Go("case",func(a *schedtest.Actor){a.Choose("pick",*n)})
}
type Base struct{}
type Factory struct{Base}
func (*Factory) Setup() func(*schedtest.Scenario) {
 return func(s *schedtest.Scenario) { s.Go("method",func(a *schedtest.Actor){a.Choose("pick",3)}) }
}
func Handle(t *testing.T) func(*schedtest.Scenario) {
 return func(s *schedtest.Scenario){ s.Go("helper",func(*schedtest.Actor){t.Helper()}) }
}
func Capture(n int) func(*schedtest.Scenario) {
 return func(s *schedtest.Scenario){ s.Go("capture",func(a *schedtest.Actor){a.Choose("pick",n)}) }
}
func Generic[T any]() func(*schedtest.Scenario) {
 return func(s *schedtest.Scenario){}
}
var Pair = []func(*schedtest.Scenario){func(s *schedtest.Scenario){},func(s *schedtest.Scenario){}}
`
	const host = `package example
import (
 "os"
 "strings"
 "testing"
 "doccheck/lib"
 "github.com/loov/schedtest"
)
func TestLiterals(t *testing.T) {
 src,err:=os.ReadFile("lib/lib.go")
 if err!=nil {t.Fatal(err)}
 edit:="\n"+strings.Replace(string(src),",2)",",4)",1)
 edit=strings.Replace(edit,",3)",",6)",1)
 edit=strings.Replace(edit,"*n)","*n+1)",1)
 cfg:=schedtest.ModelConfig{Overlay:map[string][]byte{"lib.go":[]byte(edit)}}
 wrong:=strings.Replace(edit,"(*Factory)","(*Base)",1)
 wrong=strings.Replace(wrong,"var Case =","var Case = other\nvar other =",1)
 invalid:=schedtest.ModelConfig{Overlay:map[string][]byte{"lib.go":[]byte(wrong)}}
 shared:=cfg
 shared.SharedMemory=true
 schedtest.RunWithVariants(t,[]schedtest.ModelConfig{cfg,shared,invalid},func(t *testing.T){
  n:=5
  f:=new(lib.Factory)
  for _,c:=range []schedtest.ModelConfig{{},{SharedMemory:true},cfg,shared}{
   factory,method,input:=2,3,n
   if c.Overlay!=nil {factory,method,input=4,6,n+1}
   if got:=c.Check(t,lib.New(),schedtest.Options{});!got.Complete || got.Runs!=factory {t.Fatalf("factory want %d: %v",factory,got)}
   if got:=c.Check(t,f.Setup(),schedtest.Options{});!got.Complete || got.Runs!=method {t.Fatalf("method want %d: %v",method,got)}
   m,err:=c.CompileCase(&n,lib.Case)
   if err!=nil {t.Fatal(err)}
   if got:=m.Search(t,schedtest.Options{});!got.Complete || got.Runs!=input {t.Fatalf("case want %d: %v",input,got)}
  }
  if _,err:=invalid.Compile(f.Setup());err==nil || !strings.Contains(err.Error(),"enclosing declaration"){t.Fatalf("promoted method: %v",err)}
  if _,err:=invalid.CompileCase(&n,lib.Case);err==nil || !strings.Contains(err.Error(),"enclosing declaration"){t.Fatalf("changed variable: %v",err)}
  for text,setup:=range map[string]func(*schedtest.Scenario){
    "captured variable":lib.Capture(2),
    "captured testing handle":lib.Handle(t),
    "type arguments":lib.Generic[int](),
    "own line":lib.Pair[1],
  }{
   if _,err:=schedtest.Compile(setup);err==nil || !strings.Contains(err.Error(),text){t.Errorf("want %q, got %v",text,err)}
  }
 })
}
`
	for name, src := range map[string]string{"lib/lib.go": lib, "example_test.go": host} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, flags := range [][]string{{}, {"-trimpath"}} {
		if out, err := goTest(dir, flags...); err != nil {
			t.Fatalf("%v: %v\n%s", flags, err, out)
		}
	}
}

// A trimmed Go build can reuse a dependency compiled in another checkout.
// A line directive outside its directory still records an absolute path.
func TestTrimmedImportAcrossCheckouts(t *testing.T) {
	t.Setenv("SCHEDTEST_SSA_CACHE", "off")
	const fixtures = "internal/compiler/testdata/linepaths"
	for range 2 {
		dir := docModule(t)
		if err := os.CopyFS(filepath.Join(dir, "redirect"), os.DirFS(fixtures+"/redirect")); err != nil {
			t.Fatal(err)
		}
		const body = `package example
import (
	"testing"
	"doccheck/redirect"
	"github.com/loov/schedtest"
)
func TestImport(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		if got := schedtest.Check(t, redirect.Imported, schedtest.Options{}); got.Runs != 5 {
			t.Fatal(got)
		}
	})
}
`
		if err := os.WriteFile(filepath.Join(dir, "setup_test.go"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if out, err := goTest(dir, "-trimpath", "."); err != nil {
			t.Fatal(err, out)
		}
	}
}

func TestChildBoundaryScope(t *testing.T) {
	dir := docModule(t)
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	write := func(name, code string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("scope_test.go", `package example
import("os";"testing";"github.com/loov/schedtest")
func check(t testing.TB){
 for _,key:=range []string{"SCHEDTEST_SSA_RESULT","SCHEDTEST_SSA_SOURCES"}{
   if _,ok:=os.LookupEnv(key);ok{t.Errorf("%s would leak into nested tests",key)}
 }
}
func TestScope(t *testing.T){ schedtest.Run(t,func(t *testing.T){check(t)}) }
func BenchmarkScope(b *testing.B){schedtest.RunBenchmark(b,func(b *testing.B){check(b)})}
func TestDuplicate(t *testing.T){for range 2 {schedtest.Run(t,func(t *testing.T){})}}
`)
	if out, err := goTest(dir, "-run=TestScope", "-bench=BenchmarkScope", "-benchtime=1x", "."); err != nil {
		t.Error(err, out)
	}
	write("host_test.go", `//go:build !schedtest_ssa

package example
import("testing";"github.com/loov/schedtest")
func TestMain(*testing.M){schedtest.CompiledTestMain(nil)}
`)
	if out, err := goTest(dir, "-run=TestDuplicate", "."); err == nil || !strings.Contains(out, "one Run per test") {
		t.Error(err, out)
	}
}

func TestCaseOverlayLibraryFields(t *testing.T) {
	dir := docModule(t)
	const src = `package example
import ("testing";"sync"; "github.com/loov/schedtest")
type Lock struct { Mu sync.Mutex }
func lock(s *schedtest.Scenario,x *Lock){s.Go("check",func(*schedtest.Actor){x.Mu.Lock();x.Mu.Unlock()})}
func stamp(s *schedtest.Scenario,x *Stamp){s.Go("check",func(*schedtest.Actor){})}
func history(s *schedtest.Scenario,h *schedtest.History[int,int],x *Stamp){s.Go("check",func(*schedtest.Actor){ h.End(h.Begin(1),1) })}
func step(s,x int)(int,int){return s,x}
func TestCases(t *testing.T){
 configs:=[]schedtest.ModelConfig{}
 for _, fields:=range []string{"At time.Time","At time.Duration"}{
  configs=append(configs,schedtest.ModelConfig{Overlay:map[string][]byte{"stamp.go":[]byte("package example\nimport \"time\"\ntype Stamp struct{"+fields+"}\n")}})
 }
 schedtest.RunWithVariants(t,configs,func(t *testing.T){
  for i,cfg:=range configs{
   if _,err:=cfg.CompileCase(new(Lock),lock);err!=nil{t.Fatal(err)}
   _,ordinary:=cfg.CompileCase(new(Stamp),stamp)
   _,linear:=cfg.CompileLinearCase(0,step,Stamp{},history)
   for _,err:=range []error{ordinary,linear}{ if (err==nil)!=(i==0){ t.Fatalf("edit %d: %v",i,err) } }
  }
 })
}
`
	for name, code := range map[string]string{"case_test.go": src, "stamp.go": "package example\nimport \"time\"\ntype Stamp struct { At time.Time }\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := goTest(dir, "."); err != nil {
		t.Fatal(err, out)
	}
}
