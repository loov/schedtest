package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/gosource"
)

// module changes to a new module that requires this checkout and writes
// files into it.
func module(t *testing.T, name string, files map[string]string) {
	t.Helper()
	t.Setenv("GOFLAGS", "-mod=mod")
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	files["go.mod"] = fmt.Sprintf("module example.test/%s\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", name, root)
	for path, body := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// load reads a failure record written by the command.
func load(t *testing.T, path string) command.Record {
	t.Helper()
	var f command.Record
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// TestWorkflow exercises failure capture, replay and minimization through the
// command line.
func TestWorkflow(t *testing.T) {
	module(t, "cli", map[string]string{
		"model_test.go": `package example
 import("testing";"github.com/loov/schedtest")
 //schedtest:scenario
 func Lost(s *schedtest.Scenario){
 var x int
 var done bool
 s.Go("one",func(a *schedtest.Actor){x=1})
 s.Go("two",func(a *schedtest.Actor){x++; x++; done=true})
 s.Invariant(func()bool{return !(done && x==1)})
 }
 func TestLost(t *testing.T){newLost().Test(t, schedtest.Options{})}
 func TestPanics(t *testing.T){schedtest.Test(t,func(s *schedtest.Scenario){s.Go("boom",func(a *schedtest.Actor){panic("broken")})},schedtest.Options{})}
 func TestOther(t *testing.T){schedtest.Test(t,func(s *schedtest.Scenario){s.Go("ok",func(a *schedtest.Actor){})},schedtest.Options{})}
 func TestShort(t *testing.T){if testing.Short(){t.Fatal("short")}}`,
	})
	// TestLost and TestPanics both fail. The saved record must not depend
	// on which test binary wrote its report first.
	if err := run([]string{"explore", "./..."}); exitCode(err) != 1 {
		t.Fatal("expected test failure", err)
	}
	original := load(t, "failure.json")
	if original.Schedule != "1,0" || original.Test != "TestLost" || original.Package != "example.test/cli" {
		t.Fatalf("%+v", original)
	}
	// A second run must refuse before it runs the tests and loses the record.
	if err := run([]string{"explore", "-run", "TestLost", "."}); err == nil || !strings.Contains(err.Error(), "choose a new path with -out") {
		t.Fatal("expected refusal to overwrite failure.json", err)
	}
	// Reports saved before Violation moved to schedtest use its old package name.
	data, err := os.ReadFile("failure.json")
	if err != nil {
		t.Fatal(err)
	}
	old := original
	old.Version = 0
	old.Cause = strings.Replace(old.Cause, "schedtest.Violation ", "scheduler.Violation ", 1)
	legacy, err := json.Marshal(old)
	if err != nil || old.Cause == original.Cause {
		t.Fatal(err, old)
	}
	if err := os.WriteFile("failure.json", legacy, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"replay", "-out", "replayed.json", "failure.json"}); exitCode(err) != 1 {
		t.Fatal("expected reproduced failure", err)
	}
	if got := load(t, "replayed.json"); got != original {
		t.Fatalf("replayed %+v, want %+v", got, original)
	}
	if err := run([]string{"minimize", "failure.json"}); exitCode(err) != 1 {
		t.Fatal("expected reproduced failure", err)
	}
	if got := load(t, "minimized.json"); got.Test != original.Test || got.Package != original.Package || got.Cause != original.Cause || got.Schedule == "" {
		t.Fatalf("minimized %+v, want %+v", got, original)
	}
	// The initial state passes, so the recorded failure cannot reproduce.
	if err := os.WriteFile("stale.json", []byte(strings.Replace(string(data), `"1,0"`, `"[]"`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"replay", "stale.json"}); exitCode(err) != statusNotReproduced {
		t.Fatal("expected a failure that does not reproduce", err)
	}
	for _, args := range [][]string{{"explore", "-out", "panic.json", "-run", "TestPanics", "."}, {"minimize", "-out", "panic-min.json", "panic.json"}} {
		if err := run(args); exitCode(err) != 1 {
			t.Fatal("expected panic", err)
		}
	}
	if got := load(t, "panic-min.json"); got.Test != "TestPanics" {
		t.Fatalf("%+v", got)
	}
	// Arguments after -- reach go test.
	if err := run([]string{"explore", "-run", "TestShort", "-out", "short.json", "."}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"explore", "-run", "TestShort", "-out", "short.json", ".", "--", "-short"}); exitCode(err) != 1 {
		t.Fatal("expected -short to reach the test", err)
	}
	if _, err := os.Stat("schedtest_gen_test.go"); !os.IsNotExist(err) {
		t.Fatal("exploration wrote a generated file", err)
	}
}

// TestUsage checks that command line mistakes exit with status 2 before
// running anything, and that flags of other commands are rejected.
func TestUsage(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := (command.Record{Package: ".", Test: "TestA", Schedule: "0", Cause: "x"}).Save("saved.json"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		code int
	}{
		{nil, 2},
		{[]string{"-h"}, 0},
		{[]string{"explore", "-h"}, 0},
		{[]string{"bogus"}, 2},
		{[]string{"explore", "a", "b"}, 2},
		{[]string{"replay"}, 2},
		{[]string{"minimize", "a.json", "b.json"}, 2},
		{[]string{"replay", "-run", "x", "f.json"}, 2},
		{[]string{"explore", "-cpu", "x.out", "."}, 2},
		{[]string{"explore", "-native", "Box", "."}, 2},
		{[]string{"explain", "-out", "x.json"}, 2},
		{[]string{"explain", ".", "--", "-v"}, 2},
		{[]string{"explore", "-compiled", "-overlay=false", "."}, 2},
		{[]string{"profile", "./..."}, 2},
		{[]string{"explore", ".", "--", "./sub"}, 2},
		{[]string{"explore", ".", "--", "-v", "./sub"}, 2},
		{[]string{"explore", ".", "--", "-timeout", "1h", "./sub"}, 2},
		{[]string{"explore", ".", "--", "-myflag", "value", "./sub"}, 2},
		{[]string{"explore", ".", "--", "-myflag", "value", "-c"}, 2},
		{[]string{"explore", ".", "--", "-args", "-myflag", "-test.list=."}, 2},
		{[]string{"replay", "saved.json", "--", "-schedtest.replay=1"}, 2},
		{[]string{"replay", "saved.json", "--", "-args", "-schedtest.replay", "1"}, 2},
		{[]string{"explore", ".", "--", "-overlay=x.json"}, 2},
		{[]string{"explore", "-run=A", ".", "--", "-run=B"}, 2},
		{[]string{"explore", "-run=A", ".", "--", "-test.run", "B"}, 2},
		{[]string{"replay", "saved.json", "--", "-run=B"}, 2},
		{[]string{"profile", ".", "--", "-cpuprofile=x.out"}, 2},
		{[]string{"profile", ".", "--", "--test.cpuprofile", "x.out"}, 2},
		{[]string{"explore", ".", "--", "-c"}, 2},
		{[]string{"explore", ".", "--", "-n"}, 2},
		{[]string{"explore", ".", "--", "-list=."}, 2},
		{[]string{"explore", ".", "--", "-test.list", "."}, 2},
		{[]string{"explore", ".", "--", "-count=0"}, 2},
		{[]string{"explore", ".", "--", "-count=2", "-test.count", "0x0"}, 2},
		{[]string{"replay", "saved.json", "--", "-args", "-test.count=0"}, 2},
		{[]string{"explore", ".", "--", "-C", "sub"}, 2},
		{[]string{"profile", ".", "--", "-o", "x.test"}, 2},
		{[]string{"replay", "saved.json", "--", "-skip=TestA"}, 2},
		{[]string{"minimize", "saved.json", "--", "--test.skip", "TestA"}, 2},
		// Without a refusal, these fail because the directory has no module.
		{[]string{"explore", ".", "--", "-gcflags", "-c=1"}, 1},
		{[]string{"explore", ".", "--", "-c=false", "-n=0", "-list="}, 1},
		{[]string{"explore", ".", "--", "-c", "-c=false"}, 1},
		{[]string{"explore", ".", "--", "-count=0", "-count=2"}, 1},
		{[]string{"explore", ".", "--", "-timeout", "1h", "-c"}, 2},
		{[]string{"replay", "saved.json", "--", "-skip="}, 1},
		{[]string{"explore", ".", "--", "-myflag", "value", "-v", "-args", "-c", "-x", "./sub"}, 1},
		{[]string{"explore", ".", "--", "-v", "--", "-c"}, 1},
		{[]string{"replay", "missing.json"}, 1},
	} {
		if err := run(tc.args); exitCode(err) != tc.code {
			t.Errorf("%q: got %v (status %d), want status %d", tc.args, err, exitCode(err), tc.code)
		}
	}
}

// TestGoFlagsRefused checks that GOFLAGS cannot make a run pass without
// running the test, and that flags with no effect stay allowed.
func TestGoFlagsRefused(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := (command.Record{Package: ".", Test: "TestA", Schedule: "0", Cause: "x"}).Save("saved.json"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		env    string
		args   []string
		refuse bool
	}{
		{"-skip=TestSub", []string{"replay", "saved.json"}, true},
		{"--test.skip=TestSub", []string{"minimize", "saved.json"}, true},
		{"'-skip=A B'", []string{"replay", "saved.json"}, true},
		{"-list=.", []string{"explore"}, true},
		{"-c", []string{"explore"}, true},
		{"-n", []string{"profile"}, true},
		{"-overlay=x.json", []string{"explore"}, true},
		{"-skip=TestSub", []string{"explore"}, false},
		{"-skip=TestSub", []string{"replay", "saved.json", "--", "-skip="}, false},
		{"-skip=TestSub -skip=", []string{"replay", "saved.json"}, false},
		{"-c=false -list= -overlay=", []string{"explore"}, false},
		{"-c", []string{"explore", ".", "--", "-c=false"}, false},
		// The command overrides these.
		{"-count=0 -run=B", []string{"replay", "saved.json"}, false},
		{"-cpuprofile=x -o=y", []string{"profile"}, false},
	} {
		t.Setenv("GOFLAGS", tc.env)
		// Without a refusal, a run fails because the directory has no module.
		if err := run(tc.args); (exitCode(err) == 2) != tc.refuse || err == nil {
			t.Errorf("GOFLAGS=%s %q: got %v, want a refusal %v", tc.env, tc.args, err, tc.refuse)
		}
	}
}

// TestGoTestFlags compares the table of go test flags with the usage of the
// go command, which names the value of each flag that needs one. The table
// can hold flags of newer releases.
func TestGoTestFlags(t *testing.T) {
	out, _ := exec.Command("go", "test", "-h").CombinedOutput()
	found := 0
	for line := range strings.Lines(string(out)) {
		line, ok := strings.CutPrefix(line, "  -")
		if !ok {
			continue
		}
		line, _, _ = strings.Cut(line, "\t") // the help of a flag with one letter
		name, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		if takesValue, known := goTestFlags[strings.TrimPrefix(name, "test.")]; !known || takesValue != (value != "") {
			t.Errorf("-%s %s: goTestFlags has %v, %v", name, value, takesValue, known)
		}
		found++
	}
	if found == 0 {
		t.Skip("go test -h lists no flags before Go 1.28")
	}
}

// TestProfile checks that profile writes a new CPU profile and refuses to
// replace one.
func TestProfile(t *testing.T) {
	module(t, "profile", map[string]string{
		"p_test.go": `package p
import ("testing";"github.com/loov/schedtest")
func TestPass(t *testing.T){schedtest.Test(t,func(s *schedtest.Scenario){s.Go("ok",func(a *schedtest.Actor){})},schedtest.Options{})}`,
	})
	if err := run([]string{"profile", "-cpu", "p.cpu", "."}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("p.cpu"); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"profile", "-cpu", "p.cpu", "."}); err == nil || !strings.Contains(err.Error(), "choose a new path with -cpu") {
		t.Fatal("expected refusal to overwrite the profile", err)
	}
	// -outputdir must not move the profile, and -c, which writes none, is
	// refused.
	if err := run([]string{"profile", "-cpu", "q.cpu", ".", "--", "-outputdir=" + t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("q.cpu"); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"profile", "-cpu", "r.cpu", ".", "--", "-c"}); exitCode(err) != 2 || !strings.Contains(err.Error(), "would run no test") {
		t.Fatal("expected a refusal of -c", err)
	}
}

// TestExplain checks that explain reports on a package with a scenario.
func TestExplain(t *testing.T) {
	module(t, "explain", map[string]string{
		"box.go":      "package box\nimport \"sync\"\ntype Box struct{ mu sync.Mutex; n int }\nfunc (b *Box) Put(){ b.mu.Lock(); defer b.mu.Unlock(); b.n++ }\n",
		"box_test.go": "package box\n//schedtest:scenario Fill Box.Put*2\n",
	})
	if err := run([]string{"explain"}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"explain", "./missing"}); exitCode(err) != 1 {
		t.Fatal("expected a missing package error", err)
	}
	if err := run([]string{"explain", "example.test/explain"}); err != nil {
		t.Fatal("import path:", err)
	}
	if err := run([]string{"explain", "./..."}); exitCode(err) != 2 {
		t.Fatal("expected a usage error for a pattern", err)
	}
	t.Run("write error", func(t *testing.T) {
		out, err := os.CreateTemp(t.TempDir(), "output")
		if err != nil {
			t.Fatal(err)
		}
		if err := out.Close(); err != nil {
			t.Fatal(err)
		}
		previous := os.Stdout
		defer func() { os.Stdout = previous }()
		os.Stdout = out
		if err := run([]string{"explain"}); err == nil {
			t.Fatal("ignored output error")
		}
	})
}

// TestInstalledBuildSettings runs a schedtest binary that was built with
// its own tag, which must not select files of the package it reads.
func TestInstalledBuildSettings(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "schedtest.exe")
	if out, err := exec.Command("go", "build", "-tags=tool", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	module(t, "installed", map[string]string{
		"box.go":      "package box\nimport \"sync\"\ntype Box struct{ mu sync.Mutex; n int }\n",
		"tool.go":     "//go:build tool\n\npackage box\nfunc (b *Box) Tool(){ b.mu.Lock(); b.n++; b.mu.Unlock() }\n",
		"plain.go":    "//go:build !tool\n\npackage box\nfunc (b *Box) Put(){ b.mu.Lock(); b.n++; b.mu.Unlock() }\n",
		"box_test.go": "package box\n//schedtest:scenario Fill Box.Put*2\n",
	})
	if out, err := exec.Command(bin, "explain").CombinedOutput(); err != nil || !strings.Contains(string(out), "selects Box.Put") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestOverlayPackages checks that each package gets its own generated tests
// without changing the source files.
func TestOverlayPackages(t *testing.T) {
	const stale = "// Code generated by schedgen. DO NOT EDIT.\npackage box\nvar _ = stale\n"
	module(t, "overlay", map[string]string{
		"box.go": `package box
import "sync"
type Box struct{ mu sync.Mutex; n int }
func (b *Box) put(){ b.mu.Lock(); defer b.mu.Unlock(); b.n++ }
`,
		"box_sched_test.go": `package box
import ("testing"; "github.com/loov/schedtest")
//schedtest:scenario Fill Box.put*2
func TestFill(t *testing.T){newFill().Test(t, schedtest.Options{})}
`,
		"schedtest_gen_test.go": stale,
		"nested/main_test.go": `package nested
import ("testing"; "github.com/loov/schedtest")
//schedtest:scenario
func Single(s *schedtest.Scenario){s.Go("one",func(a *schedtest.Actor){a.Step("write")})}
func TestSingle(t *testing.T){newSingle().Test(t, schedtest.Options{})}
`,
		"other/main_test.go": `package other
import "testing"
func TestLiteral(t *testing.T){ t.Log("//schedtest:scenario") }
`,
	})
	if err := run([]string{"explore", "./..."}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile("schedtest_gen_test.go"); err != nil || string(got) != stale {
		t.Fatal("changed the checked-in file", err)
	}
	if _, err := os.Stat("nested/schedtest_gen_test.go"); !os.IsNotExist(err) {
		t.Fatal("wrote generated code to nested package", err)
	}
	if err := os.WriteFile("schedtest_gen_test.go", []byte("package box\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"explore", "."}); err == nil || !strings.Contains(err.Error(), "refusing to shadow") {
		t.Fatal("expected a conflict with a handwritten file", err)
	}
}

// TestNativeOverlay checks that a wrapped native call evaluates its arguments
// once and exposes the expected gates.
func TestNativeOverlay(t *testing.T) {
	const source = `package box
import ("testing"; st "github.com/loov/schedtest")
//schedtest:native
func TestBox(t *testing.T) {
	var seen, gates int
	st.Search(t, func(r *st.Run) {
		var b Box
		r.State = func(s *st.State){s.Int(b.n)}
		r.Before = func(c st.Choice){if c.Label=="Box.Add"{gates++}}
		r.Go(func(a *st.Actor){
			v:=a.Choose("pick",2)
			calls:=0
			next:=func() int {calls++;return 1}
			if b.Add(next())!=1 || calls!=1 {panic("argument count")}
			seen |= 1<<v
		})
	}, st.Options{Exact:true})
	if gates!=2 || seen!=3 { t.Fatalf("gates=%d seen=%d",gates,seen) }
}`
	module(t, "native", map[string]string{
		"box_test.go": source,
		"box.go": `package box
import "sync"
type Box struct{ mu sync.Mutex; n int }
func (b *Box) Add(n int) int {b.mu.Lock();defer b.mu.Unlock();b.n+=n;return b.n}`,
	})
	if err := run([]string{"explore", "."}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile("box_test.go"); err != nil || string(data) != source {
		t.Fatal("changed test source", err)
	}
}

// TestCompiledOverlay checks that compiled blocks are available in the overlay
// and can be disabled for comparison.
func TestCompiledOverlay(t *testing.T) {
	module(t, "blocks", map[string]string{
		"blocks_test.go": `package blocks
import (
 "testing"
 "github.com/loov/schedtest"
)
type counter struct{n int}
func scenario(s *schedtest.Scenario){
 var c counter
 s.Go("", func(a *schedtest.Actor){
  c.n+=3
  a.Step("pause")
  c.n--
  if c.n!=2 {panic("wrong result")}
 })
}
func TestBlocks(t *testing.T){
 m,err:=schedtest.Compile(scenario)
 if err!=nil || m.CompiledBlocks==0 {t.Fatal(err,m.CompiledBlocks)}
 other,err:=(schedtest.ModelConfig{Interpret:true}).Compile(scenario)
 if err!=nil || other.CompiledBlocks!=0 {t.Fatal(err,other.CompiledBlocks)}
 if m.Search(t,schedtest.Options{})!=other.Search(t,schedtest.Options{}) {t.Fatal("different schedules")}
}`,
	})
	if err := run([]string{"explore", "-compiled", "."}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("schedtest_blocks0_test.go"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// TestCompiledRegion runs loops through compiled regions: nested loops
// with slice reads, a phi swap on a back edge, and runtime errors inside
// a loop that a deferred function recovers.
func TestCompiledRegion(t *testing.T) {
	module(t, "regions", map[string]string{
		"regions_test.go": `package regions
import (
 "testing"
 "github.com/loov/schedtest"
)
type box struct{ n int }
func fib(xs []int, rounds int) int {
 a, b, s := 1, 2, 0
 for r := 0; r < rounds; r++ {
  for i := range xs {
   a, b = b, a
   s += a * xs[i] % 7
  }
 }
 return s
}
func bump(xs []int) (s int) {
 for r := 0; r < 3; r++ {
  for i := range xs {
   x := xs[i]
   xs[i] = x + 1
   s += xs[i] * (i + 1)
  }
 }
 return s
}
func past(xs []int) (n int) {
 defer func() { if recover() != nil { n = -n } }()
 for i := 0; ; i++ {
  n += xs[i]
 }
}
func wrapping[T ~int8|~uint8|~int32|~uint32|~int](x T, n int) T {
 for i:=0;i<n;i++{
  x=x*3+1
  if x==0 {x-=1}
 }
 return x
}
func small(p *[2]int, i int) (x int){
 defer func(){if recover()!=nil{x=-1}}()
 if i<0 { i-- }
 return p[i]
}
func large(p *[3]int, i int) (x int){
 defer func(){if recover()!=nil{x=-1}}()
 if i<0 { i-- }
 return p[i]
}
func field(bs []*box) (n int) {
 defer func() { if recover() != nil { n += 100 } }()
 for _, b := range bs {
  n += b.n
 }
 return n
}
func scenario(s *schedtest.Scenario){
 xs := []int{3, 1, 4, 1, 5}
 bs := []*box{{1}, {2}, nil}
 ys := make([]int, 40)
 var got [4]int
 s.Go("", func(a *schedtest.Actor){
  if wrapping(int8(85),1)!=-1 || wrapping(uint8(85),1)!=255 ||
   wrapping(int32(1431655765),1)!=-1 || wrapping(uint32(1431655765),1)!=4294967295 ||
   wrapping(int(1),2)!=13 {panic("wrong width")}
  p,q:=&[2]int{1,2},&[3]int{1,2,3}
  if small(p,1)!=2 || small(p,2)!=-1 || large(q,2)!=3 ||
   large(q,-1)!=-1 || large(nil,0)!=-1 {panic("array bounds")}
  got[0] = fib(xs, 9)
  a.Step("pause")
  got[1], got[2] = past(xs), field(bs)
  got[3] = bump(ys)
  if got != [4]int{124, -14, 103, 4920} { panic("wrong result") }
 })
}
func TestRegions(t *testing.T){
 xs := []int{3, 1, 4, 1, 5}
 if got := [4]int{fib(xs, 9), past(xs), field([]*box{{1}, {2}, nil}), bump(make([]int, 40))}; got != [4]int{124, -14, 103, 4920} { t.Fatal(got) }
 m,err:=schedtest.Compile(scenario)
 if err!=nil || m.CompiledBlocks==0 {t.Fatal(err,m.CompiledBlocks)}
 m.Search(t,schedtest.Options{})
}`,
	})
	if err := run([]string{"explore", "-compiled", "."}); err != nil {
		t.Fatal(err)
	}
}

// TestScriptReports checks that script failures are saved and replayed with
// the script context in the cause.
func TestScriptReports(t *testing.T) {
	const source = `package example
import ("testing";"github.com/loov/schedtest")
func TestPredicate(t *testing.T) {
 m,err:=schedtest.Compile(func(s *schedtest.Scenario){
   s.Predicate("done",func()bool{return false})
   s.Go("writer",func(*schedtest.Actor){})
 })
 if err!=nil {t.Fatal(err)}
 for _,name:=range []string{"initial","after"}{
   t.Run(name,func(t *testing.T){
     var script schedtest.Script
     if name=="after" {script.Run("writer")}
     script.Expect("done")
     script.Check(t,m)
   })
 }
}`
	module(t, "script", map[string]string{"script_test.go": source})
	type record struct{ Test, Schedule, Cause string }
	for name, want := range map[string]string{"initial": "[]", "after": "0"} {
		var original record
		for _, mode := range []string{"explore", "replay"} {
			file := name + "-" + mode + ".json"
			args := []string{mode, "-overlay=false", "-out", file}
			if mode == "explore" {
				args = append(args, "-run", "^TestPredicate$/^"+name+"$", ".")
			} else {
				args = append(args, name+"-explore.json")
			}
			if err := run(args); err == nil {
				t.Fatal("expected script failure")
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var got record
			if err := json.Unmarshal(data, &got); err != nil || got.Schedule != want || got.Test != "TestPredicate/"+name || !strings.Contains(got.Cause, `expected "done"`) {
				t.Fatal(string(data), err)
			}
			if mode == "explore" {
				original = got
			} else if got != original {
				t.Fatalf("replayed %+v, want %+v", got, original)
			}
		}
	}
}

// TestRecordDirectory checks that a failing test that changed the directory
// is recorded under its own package.
func TestRecordDirectory(t *testing.T) {
	module(t, "moved", map[string]string{
		"moved_test.go": `package moved
import("testing";"github.com/loov/schedtest")
func setup(s *schedtest.Scenario){s.Go("a",func(*schedtest.Actor){panic("bad")})}
func TestA(t *testing.T){t.Chdir("other");schedtest.Test(t,setup,schedtest.Options{})}
func TestB(t *testing.T){t.Chdir(t.TempDir());schedtest.Check(t,setup,schedtest.Options{})}`,
		"other/other.go": "package other\n",
	})
	for _, test := range []string{"TestA", "TestB"} {
		if err := run([]string{"explore", "-out", test + ".json", "-run", test, "."}); err == nil || err.Error() != "exit status 1" {
			t.Fatal(err)
		}
		if got := load(t, test+".json"); got.Package != "example.test/moved" || got.Test != test {
			t.Errorf("saved %+v", got)
		}
	}
}

// The same initial failure has the same schedule with or without
// memory steps. The saved scheduling mode must not depend on which
// temporary report happens to come first.
func TestSchedulingOrder(t *testing.T) {
	module(t, "order", map[string]string{"order.go": "package order\n"})
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	reports := t.TempDir()
	r := command.Record{Version: 2, Package: dir, Test: "TestOrder", Schedule: "[]", Cause: "initial"}
	r.Scheduling = command.SharedMemory
	if err := r.Save(filepath.Join(reports, "a.json")); err != nil {
		t.Fatal(err)
	}
	r.Scheduling = command.Model
	if err := r.Save(filepath.Join(reports, "b.json")); err != nil {
		t.Fatal(err)
	}
	records, err := collect(gosource.Build{}, reports)
	if err != nil || len(records) != 2 || records[0].Scheduling != command.Model {
		t.Fatalf("got %+v, %v", records, err)
	}
}

// TestLostRecord checks that a record that cannot be read, or whose
// directory has no package, does not hide the others.
func TestLostRecord(t *testing.T) {
	module(t, "lost", map[string]string{"lost.go": "package lost\n"})
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	reports := t.TempDir()
	gone := filepath.Join(dir, "gone")
	for _, r := range []command.Record{{Package: gone, Test: "TestGone", Schedule: "1", Cause: "x"}, {Package: dir, Test: "TestKept", Schedule: "2", Cause: "x"}} {
		r.Scheduling = command.Machine
		if err := r.Report(reports); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(reports, "failure-0.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	records, err := collect(gosource.Build{}, reports)
	if len(records) != 1 || records[0].Test != "TestKept" || records[0].Package != "example.test/lost" {
		t.Errorf("collected %+v", records)
	}
	if err == nil || !strings.Contains(err.Error(), "TestGone") || !strings.Contains(err.Error(), "failure-0.json") {
		t.Errorf("got %v, want an error for each lost record", err)
	}
	// The lost record can be the one to reproduce.
	replay := command.Record{Package: "example.test/lost", Test: "TestGone", Schedule: "1", Cause: "x"}
	if err := finish(os.Stdout, records, &replay, "", nil, true); exitCode(err) == statusNotReproduced {
		t.Error(err)
	}
}

// TestAlsoFailed checks that the flag printed for an empty schedule works in
// a shell.
func TestAlsoFailed(t *testing.T) {
	var out strings.Builder
	err := finish(&out, []command.Record{{}, {Package: "p", Test: "TestA", Schedule: "[]"}, {Package: "p", Test: "TestB", Schedule: "0,1.1"}}, nil, "", nil, false)
	if exitCode(err) != 1 {
		t.Fatal(err)
	}
	if want := "Also failed: p TestA -schedtest.replay='[]'\nAlso failed: p TestB -schedtest.replay=0,1.1\n"; out.String() != want {
		t.Fatalf("printed %q, want %q", out.String(), want)
	}
}

// TestOldCause checks that a failure file saved before deadlocks dropped
// their actor from the recorded cause still reproduces.
func TestOldCause(t *testing.T) {
	module(t, "oldcause", map[string]string{
		"model_test.go": `package example
 import("testing";"github.com/loov/schedtest")
 func TestStuck(t *testing.T){schedtest.Machine[int]{Actors:1,
 Offer:func(s,_ int)(string,int){if s==0{return "step",1};return "",0},
 Resume:func(int,schedtest.Choice)int{return 1},
 Terminal:func(int)error{return schedtest.Deadlock(0)}}.Search(t,schedtest.Options{})}`,
	})
	if err := run([]string{"explore", "."}); exitCode(err) != 1 {
		t.Fatal("expected test failure", err)
	}
	f := load(t, "failure.json")
	f.Version = 0
	f.Cause = "schedtest.Deadlock deadlock: actor 0 is blocked"
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("old.json", data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"replay", "-out", "replayed.json", "old.json"}); exitCode(err) != 1 {
		t.Fatal("expected reproduced failure", err)
	}
	if got := load(t, "replayed.json"); got.Cause != "schedtest.Deadlock" {
		t.Fatalf("replayed %+v", got)
	}
}

// TestOldFormat replays failure files written by the release before
// failure signatures changed. testdata/oldformat holds the test file they
// came from.
func TestOldFormat(t *testing.T) {
	dir, err := filepath.Abs("testdata/oldformat")
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(dir, "old_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	module(t, "oldformat", map[string]string{"old_test.go": string(source)})
	for _, name := range []string{"fatal", "nativedeadlock", "linear", "reference", "progress", "cycle"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name+".json")
			out := name + ".json"
			if err := run([]string{"replay", "-out", out, path}); exitCode(err) != 1 {
				t.Fatal("expected reproduced failure", err)
			}
			want, got := load(t, path), load(t, out)
			if got.Package != want.Package || got.Test != want.Test || got.Schedule != want.Schedule || got.Cause == "" {
				t.Fatalf("replayed %+v for %+v", got, want)
			}
		})
	}
}

// TestReplayBuildFailure exits with 1, not "did not reproduce", when go
// test fails without writing a failure record, as when the package does
// not build.
func TestReplayBuildFailure(t *testing.T) {
	module(t, "broken", map[string]string{"model_test.go": "package example\nfunc TestX(t *testing.T) { undefined() }\n"})
	data, err := json.Marshal(command.Record{Package: "example.test/broken", Test: "TestX", Schedule: "0", Cause: "schedtest.Deadlock"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("failure.json", data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"replay", "failure.json"}); exitCode(err) != 1 {
		t.Fatal("expected status 1", err)
	}
}

// TestBuildFlags explores a scenario behind a build tag. The tag after --
// must reach the overlay, the block compiler and the listing of the failed
// package, not only go test.
func TestBuildFlags(t *testing.T) {
	module(t, "tagged", map[string]string{
		"model_test.go": `//go:build integration

package tagged
import ("testing";"github.com/loov/schedtest")
//schedtest:scenario
func Lost(s *schedtest.Scenario){
 var x int
 s.Go("one",func(a *schedtest.Actor){x++})
 s.Invariant(func()bool{return x==0})
}
func TestLost(t *testing.T){newLost().Test(t, schedtest.Options{})}
`,
	})
	for _, flags := range [][]string{{"-tags=integration"}, {"-v", "--tags", "integration"}} {
		os.Remove("failure.json")
		if err := run(append([]string{"explore", ".", "--"}, flags...)); exitCode(err) != 1 {
			t.Fatal("expected a violation", err)
		}
		if got := load(t, "failure.json"); got.Test != "TestLost" || got.Package != "example.test/tagged" {
			t.Fatalf("%q: %+v", flags, got)
		}
	}
}

// TestModfile interprets a scenario that depends on another version of a
// module when the tests are built with another go.mod or overlay file.
func TestModfile(t *testing.T) {
	module(t, "modfile", map[string]string{
		"one/go.mod":  "module example.test/dep\n\ngo 1.26.0\n",
		"one/dep.go":  "package dep\nconst Version = 1\n",
		"two/go.mod":  "module example.test/dep\n\ngo 1.26.0\n",
		"two/dep.go":  "package dep\nconst Version = 2\n",
		"sub/want.go": "package sub\nconst want = 1\n",
		"want2":       "package sub\nconst want = 2\n",
		"sub/sub_test.go": `package sub
import ("testing";"github.com/loov/schedtest";"example.test/dep")
func TestVersion(t *testing.T){
 m,err:=schedtest.CompileCase([2]int{dep.Version,want},func(s *schedtest.Scenario,built [2]int){
  s.Go("one",func(a *schedtest.Actor){if built[0]!=dep.Version||built[1]!=want{a.Fatal("interpreted",dep.Version,want)}})
 })
 if err!=nil {t.Fatal(err)}
 m.Search(t,schedtest.Options{})
}`,
	})
	data, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"go.mod": "one", "ci.mod": "two"} {
		text := string(data) + "require example.test/dep v0.0.0\nreplace example.test/dep => ./" + dir + "\n"
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(dir, "sub/want.go"): filepath.Join(dir, "want2")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("overlay.json", overlay, 0600); err != nil {
		t.Fatal(err)
	}
	for _, flags := range [][]string{
		nil,
		{"-modfile=ci.mod", "-overlay=overlay.json"},
		{"-modfile", "ci.mod", "--overlay", "overlay.json"},
	} {
		if err := run(append([]string{"explore", "-overlay=false", "./sub", "--"}, flags...)); err != nil {
			t.Errorf("%q: %v", flags, err)
		}
	}
	t.Setenv("GOFLAGS", "-mod=mod -modfile=ci.mod")
	if err := run([]string{"explore", "-overlay=false", "./sub"}); err != nil {
		t.Errorf("relative GOFLAGS: %v", err)
	}
	// The interpreter reads the same files when go test runs on its own.
	t.Setenv("GOFLAGS", "-mod=mod -overlay="+filepath.Join(dir, "overlay.json"))
	if out, err := exec.Command("go", "test", "./sub").CombinedOutput(); err != nil {
		t.Errorf("go test: %v\n%s", err, out)
	}
	// The generated overlay would replace one from GOFLAGS.
	t.Setenv("GOFLAGS", "-mod=mod -overlay=overlay.json")
	if err := run([]string{"explore", "-overlay=false", "./sub"}); err != nil {
		t.Errorf("GOFLAGS: %v", err)
	}
	if err := run([]string{"explore", "./sub"}); exitCode(err) != 2 {
		t.Errorf("GOFLAGS with the generated overlay: got %v", err)
	}
	// Quotes let the path have a space.
	if err := os.Mkdir("my dir", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename("overlay.json", "my dir/overlay.json"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOFLAGS", "-mod=mod '-overlay=my dir/overlay.json'")
	if err := run([]string{"explore", "-overlay=false", "./sub"}); err != nil {
		t.Errorf("quoted GOFLAGS: %v", err)
	}
	if err := run([]string{"explore", "./sub"}); exitCode(err) != 2 {
		t.Errorf("quoted GOFLAGS with the generated overlay: got %v", err)
	}
}

// TestOwnFlags passes flags and arguments of the tests after --. They must
// not hide the package or the schedule to replay.
func TestOwnFlags(t *testing.T) {
	module(t, "own", map[string]string{
		"own.go": "package own\n",
		"sub/sub_test.go": `package sub
import ("flag";"os";"strings";"testing";"github.com/loov/schedtest")
var mine = flag.String("myflag","","")
var bad = flag.Bool("bad",false,"")
func TestMine(t *testing.T){
 if *mine!="1" || flag.Arg(0)!="" && strings.Join(flag.Args()," ")!="a -b" {t.Fatal(*mine,flag.Args())}
 if !*bad {return}
 runs := 0
 defer func(){
  if flag.Lookup("schedtest.replay").Value.String()=="" {return}
  if runs!=1 {panic("searched")}
  if err:=os.WriteFile("replayed",nil,0600);err!=nil{panic(err)}
 }()
 schedtest.Test(t,func(s *schedtest.Scenario){
  runs++
  s.Go("one",func(a *schedtest.Actor){a.Step("x");a.Fatal("bad")})
 },schedtest.Options{})
}`,
	})
	for _, args := range [][]string{{"-myflag=1"}, {"-myflag", "1", "-short"}, {"-args", "-myflag", "1", "a", "-b"}} {
		os.Remove("failure.json")
		if err := run(append([]string{"explore", "./sub", "--"}, args...)); err != nil {
			t.Errorf("%q: %v", args, err)
		}
		args = append([]string{"-bad"}, args...)
		if err := run(append([]string{"explore", "./sub", "--"}, args...)); exitCode(err) != 1 {
			t.Errorf("%q: %v", args, err)
		}
		saved := load(t, "failure.json")
		if saved.Test != "TestMine" || !strings.Contains(saved.Cause, "bad") {
			t.Fatal(saved)
		}
		out := filepath.Join(t.TempDir(), "replayed.json")
		if err := run(append([]string{"replay", "-out", out, "failure.json", "--"}, args...)); exitCode(err) != 1 {
			t.Errorf("replay with %q: %v", args, err)
		}
		if got := load(t, out); got != saved {
			t.Fatalf("replayed %+v for %+v", got, saved)
		}
		if err := os.Remove(filepath.Join("sub", "replayed")); err != nil {
			t.Errorf("%q did not run exactly one replay: %v", args, err)
		}
	}
	if err := run([]string{"explore", "./sub", "--", "-myflag=2"}); exitCode(err) != 1 {
		t.Error("the flag did not reach the test:", err)
	}
}

// TestNestedRun runs a go test inside a test. The nested failure must not
// become a failure of the outer run, and the nested package must not load
// with the outer build flags. Fuzz workers are copies of the test binary and
// do need them.
func TestNestedRun(t *testing.T) {
	const scenario = `
func model(s *schedtest.Scenario){s.Go("one",func(a *schedtest.Actor){if value!=want{a.Fatal("wrong file")};a.Step("x");FAIL})}
`
	module(t, "nested", map[string]string{
		"plain/plain_test.go": `package plain
import ("os/exec";"strings";"testing")
func TestNested(t *testing.T){
 out,err:=exec.Command("go","test","../inner").CombinedOutput()
 if err==nil||!strings.Contains(string(out),"expected failure")||strings.Contains(string(out),": wrong file") {t.Fatalf("%v\n%s",err,out)}
}`,
		"outer/outer_test.go": `package outer
import ("flag";"os/exec";"strings";"testing";"github.com/loov/schedtest")
var _ = flag.String("custom","","")
const want = 2
//schedtest:scenario
func Lost(s *schedtest.Scenario){var n int;s.Go("a",func(a *schedtest.Actor){n++})}
func TestLost(t *testing.T){newLost().Test(t,schedtest.Options{})}
func TestNested(t *testing.T){
 out,err:=exec.Command("go","test","../inner").CombinedOutput()
 if err==nil||!strings.Contains(string(out),"expected failure")||strings.Contains(string(out),": wrong file") {t.Fatalf("%v\n%s",err,out)}
}
func FuzzModel(f *testing.F){
 f.Add(1)
 f.Fuzz(func(t *testing.T,n int){schedtest.Check(t,model,schedtest.Options{})})
}` + strings.Replace(scenario, "FAIL", "", 1),
		"outer/on.go":  "//go:build extra\n\npackage outer\nconst value = 2\n",
		"outer/off.go": "//go:build !extra\n\npackage outer\nconst value = 1\n",
		"inner/inner_test.go": `package inner
import ("testing";"github.com/loov/schedtest")
const want = 1
func TestInner(t *testing.T){schedtest.Check(t,model,schedtest.Options{})}` + strings.Replace(scenario, "FAIL", `a.Fatal("expected failure")`, 1),
		"inner/on.go":  "//go:build extra\n\npackage inner\nconst value = 2\n",
		"inner/off.go": "//go:build !extra\n\npackage inner\nconst value = 1\n",
	})
	if err := run([]string{"explore", "-run=TestNested", "./outer", "--", "-tags=extra", "-custom", "value", "-fuzz=FuzzModel", "-fuzztime=3x"}); err != nil {
		t.Error(err)
	}
	if err := run([]string{"explore", "./plain", "--", "-tags=extra"}); err != nil {
		t.Error(err)
	}
	if err := run([]string{"explore", "./outer", "--", "-tags=extra"}); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat("failure.json"); err == nil {
		t.Errorf("recorded the nested failure: %+v", load(t, "failure.json"))
	}
}

// TestOverlayInterpreter interprets a scenario in a package whose plan and
// native wrappers exist only in the overlay. The interpreter and the block
// compiler load the package from source and must see the generated files.
func TestOverlayInterpreter(t *testing.T) {
	module(t, "mixed", map[string]string{
		"mixed_test.go": `package mixed
import ("os";"sync";"testing";"github.com/loov/schedtest")
//schedtest:native
type box struct{mu sync.Mutex; n int}
func (b *box) put(){b.mu.Lock();b.n++;b.mu.Unlock()}
//schedtest:scenario Fill box.put*2
func TestPlan(t *testing.T){newFill().Test(t, schedtest.Options{})}
func TestNative(t *testing.T){
 schedtest.Search(t,func(r *schedtest.Run){
  var b box
  r.Go(func(a *schedtest.Actor){b.put()})
 },schedtest.Options{Exact:true})
}
func model(s *schedtest.Scenario){
 var n int
 s.Go("one",func(a *schedtest.Actor){n+=3;a.Step("pause");n--;if n!=2{panic("wrong result")}})
}
func TestModel(t *testing.T){
 m,err:=schedtest.Compile(model)
 if err!=nil {t.Fatal(err)}
 m.Search(t,schedtest.Options{})
 if os.Getenv("WANT_BLOCKS")!="" && m.CompiledBlocks==0 {t.Fatal("no linked blocks")}
}`,
		"mixed_x_test.go": `package mixed_test
import ("testing";"github.com/loov/schedtest";"example.test/mixed")
var _ = mixed.Exported
func TestExternal(t *testing.T){
 schedtest.Check(t,func(s *schedtest.Scenario){
  var n int
  s.Go("one",func(a *schedtest.Actor){n++;a.Step("pause");n--})
 },schedtest.Options{})
}`,
		"mixed.go": "package mixed\nconst Exported = 1\n",
	})
	if err := run([]string{"explore", "."}); err != nil {
		t.Fatal(err)
	}
	// Block keys cover the source, so linked blocks show that the block
	// compiler and the interpreter loaded the same files.
	t.Setenv("WANT_BLOCKS", "1")
	if err := run([]string{"explore", "-compiled", "-run", "TestModel|TestExternal", "."}); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("go", "test", ".").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "undefined: newFill") {
		t.Fatalf("the plan must exist only in the overlay: %v\n%s", err, out)
	}
}
