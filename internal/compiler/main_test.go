package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// TestExamplesCurrent compares checked-in plans with fresh output and keeps
// generator dependencies out of production files.
func TestExamplesCurrent(t *testing.T) {
	outputs, err := filepath.Glob(filepath.Join("..", "..", "examples", "*", DefaultOutput))
	if err != nil || len(outputs) == 0 {
		t.Fatal(err, outputs)
	}
	for _, out := range outputs {
		dir := filepath.Dir(out)
		name := filepath.Base(dir)
		src, dir, err := load(gosource.Build{}, dir, out, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range src {
			if strings.HasSuffix(f.name, "_test.go") {
				continue
			}
			for _, text := range []string{"schedtest:", "github.com/loov/schedtest", "schedgen"} {
				if bytes.Contains(f.data, []byte(text)) {
					t.Errorf("%s contains %q", f.name, text)
				}
			}
		}
		generated, err := (Options{Tests: true}).build(src, dir)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join(dir, DefaultOutput))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(generated, want) {
			t.Fatalf("regenerate %s", name)
		}
	}
}

// TestRejectUnsupported checks that unsupported actor bodies produce specific
// diagnostics.
func TestRejectUnsupported(t *testing.T) {
	const head = `package demo
 import "github.com/loov/schedtest"
 type World struct{ Count int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 if !a.Step("begin"){return}
 `
	for _, tt := range []struct{ body, want string }{
		{"Run(a,w)", "recursive"},
		{"go Run(a,w)", "unsupported actor statement"},
		{"p:=&w.Count; *p++", "private int"},
		{"for w.Count>0{w.Count--}", "loop must cross"},
		{"var x int; w.Count=x", "unsupported actor statement"},
	} {
		_, err := compile("actor.go", []byte(head+tt.body+"\n}"))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", tt.body, err)
		}
	}
}

// TestGoLiteralChoiceCount checks that a Go integer literal yields the correct
// number of choices.
func TestGoLiteralChoiceCount(t *testing.T) {
	code, err := compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type World struct{ Count int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){ w.Count=a.Choose("pick",010) }
 `))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(code, []byte(`return "pick", 8`)) {
		t.Fatal(string(code))
	}
}

// TestLiveAcrossStep checks that only values needed after a suspension occupy
// frame fields.
func TestLiveAcrossStep(t *testing.T) {
	code, err := compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type World struct{ Count int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 if !a.Step("read"){return}
 tmp:=w.Count
 old:=tmp+1
 if !a.Step("write"){return}
 w.Count=old
 if !a.Step("finish"){return}
 }
 `))
	if err != nil {
		t.Fatal(err)
	}
	frame, _, _ := strings.Cut(strings.Split(string(code), "type runFrame")[1], "func ")
	if strings.Contains(frame, "tmp") || !strings.Contains(frame, "old") || !bytes.Contains(code, []byte("f.V1_old = 0")) {
		t.Fatal(string(code))
	}
}

// TestStateEncoder checks which field types the generated state encoder can
// represent.
func TestStateEncoder(t *testing.T) {
	const src = `package demo
 //schedtest:state
 type World struct{ Pending [3][]struct{ name string; size uint64 }; Active bool }
 `
	code, err := compile("state.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"cap(", "len(", "== nil", ".name", ".size", ".Active", "encodeWorld"} {
		if !bytes.Contains(code, []byte(part)) {
			t.Fatal(part, string(code))
		}
	}
	for _, bad := range []string{"*int", "map[int]int", "[]World"} {
		if _, err := compile("state.go", []byte(strings.Replace(src, "bool", bad, 1))); err == nil || !strings.Contains(err.Error(), "Active") {
			t.Fatal(err)
		}
	}
}

// TestGroupedStateDirective checks that a state directive above a type
// group is rejected rather than applied to every type in it.
func TestGroupedStateDirective(t *testing.T) {
	_, err := compile("state.go", []byte(`package demo
 //schedtest:state
 type (
 	World struct{ N int }
 	Other struct{ f func() }
 )
 `))
	if err == nil || !strings.Contains(err.Error(), "state.go:3:") || !strings.Contains(err.Error(), "inside the group") {
		t.Fatal(err)
	}
	code, err := compile("state.go", []byte(`package demo
 type (
 	//schedtest:state
 	World struct{ N int }
 	Other struct{ f func() }
 )
 `))
	if err != nil || !bytes.Contains(code, []byte("encodeWorld")) || bytes.Contains(code, []byte("encodeOther")) {
		t.Fatal(err, string(code))
	}
}

// TestScenarioDiagnostics checks the messages for statements a scenario
// function cannot hold.
func TestScenarioDiagnostics(t *testing.T) {
	for _, tt := range []struct{ body, want string }{
		{"const n = 1; _ = n", "got const"},
		{"type T int", "got type"},
		{`var x int; s.Go("a",func(a *schedtest.Actor){x=1}); var y int; _ = x+y`, "before the first actor"},
		{`var x int; s.Go("a",func(a *schedtest.Actor){x=1}); x=2; _ = x`, "AfterFunc, Invariant or Eventually"},
	} {
		_, err := compile("actors.go", []byte(`package demo
 import "github.com/loov/schedtest"
 //schedtest:scenario
 func Q(s *schedtest.Scenario){ `+tt.body+` }
 `))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", tt.body, err)
		}
	}
}

// TestExistingState checks that omitted field paths in existing structs
// resolve to the intended fields.
func TestExistingState(t *testing.T) {
	src := []byte(`package demo
 import "sync"
 type Queue struct{ mu sync.Mutex; items []struct{ n int; wake chan int } }
 `)
	for _, tt := range []struct{ state, omit, want string }{
		{"Queue", "mu", "unsupported state at w.items[i0].wake"},
		{"Queue", "mu,items[].wake,missing", `unmatched omitted field "missing"`},
		{"Queue", "mu,items[].wake", ""},
		{" Queue ", "mu, items[].wake,", ""},
		{",", "", "-state names no types"},
		{"Queue,Other", "Queue.mu,Queue.items[].wake", `unknown state type "Other"`},
	} {
		code, err := (Options{State: tt.state, Omit: tt.omit}).compile("queue.go", src)
		if tt.want == "" {
			if err != nil || !bytes.Contains(code, []byte(".n)")) || bytes.Contains(code, []byte(".wake")) {
				t.Fatal(tt, string(code), err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Fatal(tt, err)
		}
	}
}

// TestGeneratedInvalidation checks that writes invalidate cached state
// encodings.
func TestGeneratedInvalidation(t *testing.T) {
	code, err := compile("actors.go", []byte(`package demo
 import "github.com/loov/schedtest"
 //schedtest:scenario
 func Cache(s *schedtest.Scenario){
 var text string
 for range 2{s.Go("writer",func(a *schedtest.Actor){
 a.Step("read")
 before:=text
 a.Step("write")
 if before==""{text="x"}
 })}
 }
 `))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(code, []byte("Invalidate()")) || !bytes.Contains(code, []byte("Write: 1")) {
		t.Fatal(string(code))
	}
}

// TestIndexedAccess checks the field masks for a store through an index read
// from shared state.
func TestIndexedAccess(t *testing.T) {
	code, err := compile("actors.go", []byte(`package example
 import "github.com/loov/schedtest"
 type Buffer struct{ Values [2]int; Next int }
 //schedtest:actor
 func Put(a *schedtest.Actor,w *Buffer){
 a.Step("start")
 n:=w.Next
 a.Step("store")
 w.Values[n]=w.Next
 }
 //schedtest:scenario Queue Put*2
 `))
	if err != nil || !bytes.Contains(code, []byte("Read: 2, Write: 1")) || !bytes.Contains(code, []byte("w.Values[f.V0_n]")) {
		t.Fatal(err, string(code))
	}
}

// TestPackageMethods checks that generation resolves methods across files in a
// package.
func TestPackageMethods(t *testing.T) {
	dir := module(t, map[string]string{
		"model.go": `package demo
 import "sync"
 type Model struct{ first,second sync.Mutex; count int }
 func(m *Model) add(){m.count++}
 `,
		"actors.go": `package demo
 //schedtest:actor
 func(m *Model) Transfer(){
 m.first.Lock()
 defer m.first.Unlock()
 m.second.Lock()
 m.add()
 m.second.Unlock()
 }
 //schedtest:scenario TransferTest Transfer*2
 `,
	})
	for range 2 {
		if err := (Options{}).Generate(dir, filepath.Join(dir, DefaultOutput)); err != nil {
			t.Fatal(err)
		}
	}
}

// TestNativeMethods checks that native wrappers preserve arguments and select
// methods that take the lock on entry.
func TestNativeMethods(t *testing.T) {
	code, err := (Options{Native: "Box"}).compile("box.go", []byte(`package example
 import "sync"
 type Box struct{m sync.Mutex; x int}
 func(b *Box) ScheduledGet(){}
 func(b *Box) Get(i int)(int,error){b.m.Lock();defer b.m.Unlock();return b.x+i,nil}
 func(b *Box) Internal(){b.x++}
 `))
	if err != nil || !bytes.Contains(code, []byte("scheduledBoxGet")) || !bytes.Contains(code, []byte("s.Uint64(uint64(arg0))")) || bytes.Contains(code, []byte("scheduledBoxInternal")) {
		t.Fatal(err, string(code))
	}
}

// TestEventualPlan checks that an eventual condition reaches the generated
// plan.
func TestEventualPlan(t *testing.T) {
	code, err := compile("actors.go", []byte(`package example
 import "github.com/loov/schedtest"
 //schedtest:scenario
 func Write(s *schedtest.Scenario){
 var ready bool
 s.Go("actor",func(a *schedtest.Actor){a.Step("write");ready=true})
 s.Eventually(func()bool{return ready})
 }
 `))
	if err != nil || !bytes.Contains(code, []byte("plan.Eventually")) {
		t.Fatal(err, string(code))
	}
}

// TestBoundedAppend checks that an append uses the declared capacity as its
// storage bound.
func TestBoundedAppend(t *testing.T) {
	code, err := compile("actors.go", []byte(`package example
 import "github.com/loov/schedtest"
 //schedtest:scenario
 func Build(s *schedtest.Scenario){
 ids:=make([]int,0,4)
 s.Group("allocate",2,func(a *schedtest.Actor){
 a.Step("allocate")
 id:=len(ids)
 ids=append(ids,id)
 a.Step("update")
 ids[id]++
 })
 s.Invariant(func()bool{return len(ids)<=cap(ids)})
 }
 `))
	if err != nil || !bytes.Contains(code, []byte("[4]int")) {
		t.Fatal(err)
	}
	// Like Scenario.Invariant, a violation names only the position.
	if !bytes.Contains(code, []byte(`Violation("actors.go:13")`)) {
		t.Fatal(string(code))
	}
}

// TestMemberLabels checks that group members and unnamed actors started in a
// loop get the names Scenario.Group and Scenario.Go give them.
func TestMemberLabels(t *testing.T) {
	code, err := compile("actors.go", []byte(`package example
 import "github.com/loov/schedtest"
 //schedtest:scenario
 func Names(s *schedtest.Scenario){
 var x int
 s.Go("first",func(a *schedtest.Actor){x++})
 s.Group("w",2,func(a *schedtest.Actor){x++})
 for range 2{s.Go("",func(a *schedtest.Actor){x++})}
 s.Invariant(func()bool{return x>=0})
 }
 `))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`return labels1[id-1], 1`,
		`return labels3[id-3], 1`,
		`label = "w" + "[" + strconv.Itoa(id-1) + "]"`,
		`return "first"`,
	} {
		if !bytes.Contains(code, []byte(want)) {
			t.Fatal(want, string(code))
		}
	}
}

// TestRejectAmbiguousOrder rejects expressions whose evaluation order the
// generated steps cannot preserve.
func TestRejectAmbiguousOrder(t *testing.T) {
	for _, body := range []string{
		`data:=make([]int,1,2);s.Go("update",func(a *schedtest.Actor){a.Step("start");data[len(data)-1]=a.Choose("reserve",2)})`,
	} {
		src := `package demo
 import "github.com/loov/schedtest"
 //schedtest:scenario
 func Run(s *schedtest.Scenario){` + body + `}`
		if _, err := compile("actors.go", []byte(src)); err == nil {
			t.Error(body)
		}
	}
}

// TestScheduledCancellation checks that the generated timer retains its delay
// in nanoseconds.
func TestScheduledCancellation(t *testing.T) {
	code, err := compile("actors.go", []byte(`package example
 import ("github.com/loov/schedtest"; "time")
 //schedtest:scenario
 func Timeout(s *schedtest.Scenario){
 done:=make(chan bool,1)
 s.AfterFunc("deadline",2*time.Millisecond,func(a *schedtest.Actor){close(done)})
 s.Go("wait",func(a *schedtest.Actor){<-done})
 }
 `))
	if err != nil || !bytes.Contains(code, []byte("Timer0 = 2000000")) {
		t.Fatal(err)
	}
}

// TestTestOnlyEncoders checks that the generator can encode types declared in
// same-package tests.
func TestTestOnlyEncoders(t *testing.T) {
	dir := module(t, map[string]string{
		"model.go": "package demo\ntype Model struct{log func(); X int}\nfunc (*Model) EncodeState() {}",
		"probe_test.go": `package demo
 import "github.com/loov/schedtest"
 type locals struct{wait bool}
 func save(s *schedtest.State,w *Model,l *locals){ encodeModel(w,s);encodeLocals(l,s) }`,
	})
	out := filepath.Join(dir, "gen_test.go")
	for range 2 {
		if err := (Options{Tests: true, State: "Model,locals", Omit: "Model.log"}).Generate(dir, out); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDirtyArray checks that array writes identify the index the journal must
// restore.
func TestDirtyArray(t *testing.T) {
	code, err := compile("actors.go", []byte(`package demo
 import "github.com/loov/schedtest"
 //schedtest:scenario
 func Write(s *schedtest.Scenario){
 var table [129]int
 var marker string
 s.Group("write",2,func(a *schedtest.Actor){
 i:=a.Choose("slot",3)
 a.Step("update")
 table[i]++
 a.Step("flag")
 marker="done"
 })
 s.Invariant(func()bool{return marker==""||table[0]>=0})
 }`))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"TrackArray", "Touch(0", "ApplyTracked", "part1.Invalidate()"} {
		if !bytes.Contains(code, []byte(part)) {
			t.Fatal(part)
		}
	}
}

// TestExplain checks that the compiler explains which declarations it can
// handle and why others fail.
func TestExplain(t *testing.T) {
	file := filepath.Join(module(t, map[string]string{"box.go": `package example
 import "sync"
 type Box struct{ mu *sync.Mutex; items []int; note func() }
 type Unused struct{ note func() }
 func(b *Box) Get(){b.mu.Lock();b.mu.Unlock()}`}), "box.go")
	report, err := (Options{Native: "Box"}).Explain(file, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"scheduledBoxGet", "Box.mu", "Box.items", "Box.note", "box.go:"} {
		if !strings.Contains(report, want) {
			t.Fatal(report)
		}
	}
	if strings.Contains(report, "Unused") {
		t.Fatal(report)
	}

	// Actor mode reports the world but not unrelated types or functions
	// that the generator models as OnceFuncs.
	var b strings.Builder
	_, err = Options{report: &b}.compile("actors.go", []byte(`package demo
 import ("sync"; "github.com/loov/schedtest")
 type World struct{ N int; log, once func() }
 func (w *World) bind() { w.once = sync.OnceFunc(func(){}) }
 type Unused struct{ note func() }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){ a.Step("start"); w.N=1 }
 //schedtest:scenario Q Run
 `))
	if !strings.Contains(b.String(), "World.log") || strings.Contains(b.String(), "Unused") || strings.Contains(b.String(), "World.once") {
		t.Fatal(err, b.String())
	}
}

func TestSignatureAliases(t *testing.T) {
	const head = `package demo
 import "github.com/loov/schedtest"
 type A = schedtest.Actor
 type AP = *A
 type World struct{ Count int }
 type W = World
 type WP = *W
 `
	for name, decl := range map[string]string{
		"actor":    "//schedtest:actor\nfunc Run(a AP, w *World) { a.Step(\"start\"); w.Count++ }",
		"world":    "//schedtest:actor\nfunc Run(a *schedtest.Actor, w WP) { a.Step(\"start\"); w.Count++ }",
		"receiver": "//schedtest:actor\nfunc (w *W) Run(a *schedtest.Actor) { a.Step(\"start\"); w.Count++ }",
		"scenario": "type S = schedtest.Scenario\ntype SP = *S\n//schedtest:scenario\nfunc Pair(s SP){ var n int; s.Go(\"a\", func(a AP){ n++ }) }",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := compile("actor.go", []byte(head+decl)); err != nil {
				t.Fatal(err)
			}
		})
	}
	code, err := (Options{Native: "Box"}).compile("box.go", []byte(`package demo
 import "sync"
 type Box struct{ mu sync.Mutex }
 type Alias = Box
 type Ptr = *Alias
 func (b *Alias) Put(){ b.mu.Lock(); b.mu.Unlock() }
 func (b Ptr) Get(){ b.mu.Lock(); b.mu.Unlock() }
 `))
	if err != nil || !bytes.Contains(code, []byte("scheduledBoxPut")) || !bytes.Contains(code, []byte("scheduledBoxGet")) {
		t.Fatal(err, string(code))
	}
}

// TestExplainNativeWithScenarios keeps scenario helpers available during
// native and state analysis while excluding stale wrappers that would collide
// with new ones.
func TestExplainNativeWithScenarios(t *testing.T) {
	dir := module(t, map[string]string{
		"box.go": `package demo
 import "sync"
 type Box struct{ mu sync.Mutex; n int }
 func(b *Box) Add(){b.mu.Lock();b.n++;b.mu.Unlock()}
 `,
		"box_sched_test.go": `package demo
 import ("testing"; "github.com/loov/schedtest")
 //schedtest:scenario Pair Box.Add*2
 func TestPair(t *testing.T){ newPair().Test(t, schedtest.Options{}) }
 `,
	})
	if err := (Options{Tests: true}).Generate(dir, filepath.Join(dir, DefaultOutput)); err != nil {
		t.Fatal(err)
	}
	native := Options{Native: "Box", Tests: true}
	out := filepath.Join(dir, "box_native_test.go")
	if err := native.Generate(dir, out); err != nil {
		t.Fatal(err)
	}
	if err := native.Generate(dir, filepath.Join(dir, "duplicate_test.go")); err == nil || !strings.Contains(err.Error(), "scheduledBoxAdd") {
		t.Fatal(err)
	}
	report, err := native.Explain(dir, out)
	if err != nil || !strings.Contains(report, "scheduledBoxAdd") {
		t.Fatal(err, report)
	}
	// Scenario mode keeps the native wrappers that a test refers to.
	use := "package demo\nfunc use(){ _ = scheduledBoxAdd }\n"
	if err := os.WriteFile(filepath.Join(dir, "use_test.go"), []byte(use), 0600); err != nil {
		t.Fatal(err)
	}
	if report, err := (Options{Tests: true}).Explain(dir, ""); err != nil {
		t.Fatal(err, report)
	}
}

// TestExplainStaleOutput checks that Explain without an output reads the
// same files as Generate with the default output, so a stale earlier output
// that no longer matches the tests does not fail the check.
func TestExplainStaleOutput(t *testing.T) {
	dir := module(t, map[string]string{
		"a_test.go": `package demo
 import ("testing"; "github.com/loov/schedtest")
 type Stock struct{ Count int }
 //schedtest:actor
 func Bump(a *schedtest.Actor, w *Stock) { a.Step("read"); w.Count++ }
 //schedtest:actor
 func Other(a *schedtest.Actor, w *Stock) { a.Step("other"); w.Count-- }
 //schedtest:scenario Duo Bump*2 Other
 func TestDuo(t *testing.T) { newDuo().Test(t, schedtest.Options{}) }
 func done(s *duoState) bool { return s.A1[0].PC < 0 }
 `,
		DefaultOutput: header + `

package demo

type duoState struct{ A0 []int }
`,
	})
	if _, err := (Options{Tests: true}).Explain(dir, filepath.Join(dir, "plans.go")); err == nil || !strings.Contains(err.Error(), "requires a _test.go output") {
		t.Fatal(err)
	}
	if report, err := (Options{Tests: true}).Explain(dir, ""); err != nil {
		t.Fatal(err, report)
	}
	if err := (Options{Tests: true}).Generate(dir, filepath.Join(dir, DefaultOutput)); err != nil {
		t.Fatal(err)
	}
}

// TestCompoundMethodResult checks that a compound assignment keeps the result
// of an atomic method call.
func TestCompoundMethodResult(t *testing.T) {
	code, err := compile("actors.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type W struct{ Total int }
 //schedtest:atomic
 func(w *W) Read()int{return 2}
 //schedtest:actor
 func Run(a *schedtest.Actor,w *W){
 a.Step("start")
 n:=5
 n+=w.Read()
 w.Total=n
 }`))
	if err != nil || !bytes.Contains(code, []byte("+= w.Read()")) {
		t.Fatal(err, string(code))
	}
}

// TestReservedNames checks that generated names cannot shadow a constant used
// by an actor.
func TestReservedNames(t *testing.T) {
	code, err := compile("actors.go", []byte(`package demo
 import "github.com/loov/schedtest"
 const variant=11
 type W struct{ Count int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *W){
 a.Step("start")
 w.Count=variant
 }`))
	if err != nil || !bytes.Contains(code, []byte("w.Count = 11")) {
		t.Fatal(err)
	}
}

// TestWeightedWrites checks that the write estimate accounts for the number of
// actors in each group.
func TestWeightedWrites(t *testing.T) {
	code, err := compile("actors.go", []byte(`package example
import "github.com/loov/schedtest"
//schedtest:scenario
func Count(s *schedtest.Scenario) {
 var count, total int
 s.Group("write", 3, func(a *schedtest.Actor) {
  count++
 })
 s.Go("copy",func(a *schedtest.Actor){
  total=count
  count=0
 })
 s.Invariant(func()bool{return total>=0})
}
`))
	// Three actors write one field. The fourth writes both.
	if err != nil || !bytes.Contains(code, []byte("WritePercent: 63")) {
		t.Fatal(err, string(code))
	}
}

// TestMethodScenarios checks receiver compatibility when a directive combines
// methods into a plan.
func TestMethodScenarios(t *testing.T) {
	const src = `package demo
import "sync"
type Box struct{ mu sync.Mutex; x int }
func (b *Box) put(){ b.mu.Lock(); defer b.mu.Unlock(); b.x++ }
type Other struct{ mu sync.Mutex }
func (b *Other) put(){ b.mu.Lock(); b.mu.Unlock() }
type Embedded struct{ Box }
`
	for _, tc := range []struct{ plans, want string }{
		{"//schedtest:scenario Fill Box.put*2\n//schedtest:scenario Later Box.put@1ms\n//schedtest:scenario Another Other.put", ""},
		{"//schedtest:scenario Fill Box.put Other.put", "sharing a world"},
		{"//schedtest:scenario Fill Missing.put", "Missing.put"},
		{"//schedtest:scenario Fill Box.get", "Box.get"},
		{"//schedtest:scenario Fill Box.x", "Box.x"},
		{"//schedtest:scenario Fill Embedded.put", "Embedded.put"},
		{"//schedtest:scenario Fill Box..put", "Type.Method"},
		{"//schedtest:atomic Box.missing", "Box.missing"},
	} {
		_, err := (Options{Tests: true}).build([]input{
			{"box.go", []byte(src)}, {"box_sched_test.go", []byte("package demo\n" + tc.plans)},
		}, "")
		if tc.want == "" {
			if err != nil {
				t.Error(err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "box_sched_test.go:2:") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %s", tc.plans, err, tc.want)
		}
	}
}

// TestParenthesizedWrites checks that parentheses around a destination cannot
// hide a conflicting write.
func TestParenthesizedWrites(t *testing.T) {
	code, err := compile("paren.go", []byte(`package example
import "github.com/loov/schedtest"
//schedtest:scenario
func Paren(s *schedtest.Scenario) {
 var x int
 s.Go("set", func(a *schedtest.Actor) { (x) = 1 })
 s.Go("add", func(a *schedtest.Actor) { (x)++ })
 s.Invariant(func() bool { return x >= 0 })
}
`))
	// Both actors write x, so neither write commutes with the other.
	if err != nil || !bytes.Contains(code, []byte("WritePercent: 100")) {
		t.Fatal(err, string(code))
	}
}

// TestSingleFileModule checks that a single input file resolves imports in
// its own module rather than the working directory's.
func TestSingleFileModule(t *testing.T) {
	dir := module(t, map[string]string{
		"inner/inner.go": "package inner\nconst Max = 2\n",
		"actors.go": `package demo
 import ("demo/inner"; "github.com/loov/schedtest")
 var _ = inner.Max
 type World struct{ N int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 w.N=1
 }
 //schedtest:scenario Q Run
 `,
	})
	if err := (Options{}).Generate(filepath.Join(dir, "actors.go"), filepath.Join(dir, "gen.go")); err != nil {
		t.Fatal(err)
	}
}

// TestForeignTypes checks that generated code imports the packages of
// foreign named types it spells, under distinct names when two packages
// share one.
func TestForeignTypes(t *testing.T) {
	code, err := compile("actors.go", []byte(`package demo
 import ("github.com/loov/schedtest"; "time")
 type World struct{ Wait time.Duration }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 w.Wait=time.Duration(3)
 }
 //schedtest:scenario Q Run
 `))
	if err != nil || !bytes.Contains(code, []byte(`"time"`)) || !bytes.Contains(code, []byte("time.Duration(3)")) {
		t.Fatal(err, string(code))
	}

	dir := module(t, map[string]string{
		"a/inner/inner.go": "package inner\ntype Count int\n",
		"b/inner/inner.go": "package inner\ntype Count int\n",
		"actors.go": `package demo
 import ("github.com/loov/schedtest"; a "demo/a/inner"; b "demo/b/inner")
 //schedtest:scenario
 func Pair(s *schedtest.Scenario){
 var x a.Count
 var y b.Count
 s.Go("set",func(t *schedtest.Actor){x=1;y=2})
 s.Invariant(func()bool{return int(x)+int(y)>=0})
 }
 `,
	})
	out := filepath.Join(dir, "gen.go")
	if err := (Options{}).Generate(filepath.Join(dir, "actors.go"), out); err != nil {
		t.Fatal(err)
	}
	code, err = os.ReadFile(out)
	if err != nil || !bytes.Contains(code, []byte(`inner2 "demo/b/inner"`)) {
		t.Fatal(err, string(code))
	}
}

// TestForeignPackageNames checks imports of packages whose name differs from
// the last element of their path, also when that element is the numbered
// name that the generated code uses.
func TestForeignPackageNames(t *testing.T) {
	const actor = `
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("read")
 x := w.X
 y := w.Y
 a.Step("write")
 w.X = x+1
 w.Y = y+1
 }
 //schedtest:scenario Pair Run*2
`
	for _, tt := range []struct {
		name, imports, x, y string
		want                []string
	}{
		{"reserved name", `"demo/d/sync2"`, "int", "sync.Mode", []string{`sync2 "demo/d/sync2"`}},
		{"shared name", `"demo/d/kind"; other "demo/d/x/kind2"`, "kind.K", "other.K", []string{"\t\"demo/d/kind\"", `kind2 "demo/d/x/kind2"`}},
		{"version suffix", `"demo/d/unit/v2"`, "unit.U", "int", []string{`unit "demo/d/unit/v2"`}},
		{"dashed directory", `"demo/d/go-unit"`, "unit.U", "int", []string{`unit "demo/d/go-unit"`}},
		{"plain", `"demo/d/kind"`, "kind.K", "int", []string{"\t\"demo/d/kind\""}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := module(t, map[string]string{
				"d/sync2/s.go":   "package sync\ntype Mode int\n",
				"d/kind/k.go":    "package kind\ntype K int\n",
				"d/x/kind2/k.go": "package kind\ntype K int\n",
				"d/unit/v2/u.go": "package unit\ntype U int\n",
				"d/go-unit/u.go": "package unit\ntype U int\n",
				"actors.go": "package demo\n import (\"github.com/loov/schedtest\"; " + tt.imports + ")\n" +
					" type World struct{ X " + tt.x + "; Y " + tt.y + " }" + actor,
			})
			out := filepath.Join(dir, "gen.go")
			if err := (Options{}).Generate(filepath.Join(dir, "actors.go"), out); err != nil {
				t.Fatal(err)
			}
			code, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tt.want {
				if !bytes.Contains(code, []byte(want)) {
					t.Errorf("no import %s in\n%s", want, code)
				}
			}
		})
	}
}

// TestImportConflict checks that a package identifier with the name of a
// generated import is reported at its declaration.
func TestImportConflict(t *testing.T) {
	_, err := compile("actors.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type time struct{}
 type World struct{ N int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){ a.Step("start"); w.N=1 }
 //schedtest:scenario Q Run@1ms
 `))
	if err == nil || !strings.Contains(err.Error(), "actors.go:3:") || !strings.Contains(err.Error(), "rename") {
		t.Fatal(err)
	}
}

// TestSourceErrors checks that type errors in the source are reported as
// such when generated names may still be undefined.
func TestSourceErrors(t *testing.T) {
	for _, tt := range []struct{ body, want string }{
		{"w.Cnt++", "w.Cnt undefined"},
		{"w.Count=helper()", "undefined: helper"},
		{`w.Count="one"`, "cannot use"},
	} {
		_, err := (Options{Tests: true}).compile("actors_test.go", []byte(`package demo
 import ("testing"; "github.com/loov/schedtest")
 type World struct{ Count int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 `+tt.body+`
 }
 //schedtest:scenario Q Run
 func TestQ(t *testing.T){ newQ().Test(t, schedtest.Options{}) }
 `))
		if err == nil || !strings.Contains(err.Error(), "actors_test.go:7:") || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", tt.body, err)
		}
	}
	// Helpers and plan methods are lowered too, so an undefined name in
	// them is a source error rather than a hole in the type information.
	for _, tt := range []struct{ src, want string }{
		{`//schedtest:actor
 func Run(a *schedtest.Actor,w *World){ a.Step("start"); bump(a, w) }
 func bump(a *schedtest.Actor,w *World){
 a.Step("bump")
 missing = 1
 }
 //schedtest:scenario Q Run`, "actors_test.go:9:2: undefined: missing"},
		{`func (w *World) Put(){
 w.mu.Lock()
 defer w.mu.Unlock()
 missing = 1
 }
 //schedtest:scenario Q World.Put*2`, "actors_test.go:8:2: undefined: missing"},
	} {
		_, err := (Options{Tests: true}).compile("actors_test.go", []byte(`package demo
 import ("sync"; "testing"; "github.com/loov/schedtest")
 type World struct{ mu sync.Mutex; Count int }
 func TestQ(t *testing.T){ newQ().Test(t, schedtest.Options{}) }
 `+tt.src+`
 `))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", tt.src, err)
		}
	}
}

func TestGenericReceiverNames(t *testing.T) {
	_, err := compile("state.go", []byte(`package demo
//schedtest:state
type State struct{ N int }
type Box[T any] struct{}
type Pair[K, V any] struct{}
func (*(Box[T])) encodeState() {}
func (Pair[K, V]) encodeState() {}
`))
	if err != nil {
		t.Fatal(err)
	}
}

// TestGeneratedCollisions checks that a generated name used twice is
// reported at the declarations that claim it.
func TestGeneratedCollisions(t *testing.T) {
	for _, tt := range []struct{ extra, want string }{
		{"//schedtest:scenario Q Run", "actors.go:9:2: scenario Q already declared at actors.go:8"},
		{"//schedtest:scenario q Run", "actors.go:9:2: scenario q already declared at actors.go:8"},
		{"func newQ(){}", "actors.go:9:7: newQ is also declared"},
		{"func init(){}", ""},
	} {
		_, err := compile("actors.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type World struct{ Count int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 }
 //schedtest:scenario Q Run
 `+tt.extra+`
 `))
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: %v", tt.extra, err)
		}
	}
}

// TestExternalTestDirectives checks that directives in an external test
// package are rejected rather than ignored.
func TestExternalTestDirectives(t *testing.T) {
	dir := module(t, map[string]string{
		"box.go":      "package demo\nimport \"sync\"\ntype Box struct{ mu sync.Mutex; n int }\nfunc(b *Box) Add(){b.mu.Lock();b.n++;b.mu.Unlock()}\n",
		"box_test.go": "package demo_test\n//schedtest:scenario Pair Box.Add*2\n",
	})
	if err := (Options{State: "Box", Omit: "mu"}).Generate(dir, filepath.Join(dir, "state.go")); err != nil {
		t.Fatal(err)
	}
	err := (Options{Tests: true}).Generate(dir, filepath.Join(dir, DefaultOutput))
	if err == nil || !strings.Contains(err.Error(), "box_test.go") || !strings.Contains(err.Error(), "external test") {
		t.Fatal(err)
	}
}

// TestOverwriteRefusal checks that Generate leaves a file it did not write
// alone and replaces its own output.
func TestOverwriteRefusal(t *testing.T) {
	dir := module(t, map[string]string{"actors.go": `package demo
 import "github.com/loov/schedtest"
 type World struct{ N int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){ a.Step("start"); w.N=1 }
 //schedtest:scenario Q Run
 `})
	in, out := filepath.Join(dir, "actors.go"), filepath.Join(dir, "gen.go")
	for _, src := range []string{"package demo\n", header + " Hand-maintained copy\npackage demo\n"} {
		if err := os.WriteFile(out, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		if err := (Options{}).Generate(in, out); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
			t.Fatal(err)
		}
		if data, _ := os.ReadFile(out); string(data) != src {
			t.Fatal(string(data))
		}
	}
	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}
	var first os.FileInfo
	for range 2 {
		if err := (Options{}).Generate(in, out); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(out)
		if err != nil {
			t.Fatal(err)
		}
		if first != nil && !os.SameFile(first, info) {
			t.Fatal("regeneration replaced unchanged output")
		}
		first = info
	}
	if leftover, _ := filepath.Glob(filepath.Join(dir, ".schedgen-*")); len(leftover) != 0 {
		t.Fatal(leftover)
	}
	sample := filepath.Join(dir, "sample")
	if err := os.WriteFile(sample, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(sample); err != nil || info.Mode().Perm() != first.Mode().Perm() {
		t.Fatal(err, info, first)
	}
	// Regeneration keeps the mode of the output and replaces the file
	// behind a symlink rather than the link.
	if err := os.Chmod(out, 0600); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(dir, "dangling.go")
	if err := os.Symlink("missing.go", dangling); err != nil {
		t.Fatal(err)
	}
	if err := (Options{}).Generate(in, dangling); err == nil {
		t.Error("accepted a dangling output link")
	}
	if dst, err := os.Readlink(dangling); err != nil || dst != "missing.go" {
		t.Fatal("dangling link replaced", dst, err)
	}
	link := filepath.Join(dir, "link.go")
	if err := os.Symlink("gen.go", link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte(header+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := (Options{}).Generate(in, link); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("output link replaced", err)
	}
	if info, err := os.Stat(out); err != nil || info.Mode().Perm() != 0600 || info.Size() < 100 {
		t.Fatal(err, info)
	}
}

// module writes files into a temporary module that uses this checkout of
// schedtest. Loading it runs go list, which may need the module cache, so
// short tests skip it.
func module(t *testing.T, files map[string]string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("needs go list and the module cache")
	}
	t.Setenv("GOFLAGS", "-mod=mod")
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files["go.mod"] = "module demo\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => " + strconv.Quote(root) + "\n"
	for name, data := range files {
		name = filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// compile generates code for one in-memory Go file using default options.
func compile(name string, data []byte) ([]byte, error) { return Options{}.compile(name, data) }

// compile builds a one-file package with the supplied generation options.
func (o Options) compile(name string, data []byte) ([]byte, error) {
	return o.build([]input{{name, data}}, "")
}

func TestParenthesizedBounds(t *testing.T) {
	_, err := compile("actors.go", []byte(`package demo
 import "github.com/loov/schedtest"
 //schedtest:scenario
 func Bounds(s *schedtest.Scenario) {
 items := make([]int, 1, 2)
 s.Go("grow", func(a *schedtest.Actor) {
 if (len)(items) < ((cap))(items) { items[0]++ }
 })
 }`))
	if err != nil {
		t.Fatal(err)
	}
}

func TestForeignActorWorld(t *testing.T) {
	dir := module(t, map[string]string{
		"other/state.go": "package other\ntype World struct{ Count int }\n",
		"actors.go": `package demo
 import ("demo/other"; "github.com/loov/schedtest")
 type World struct{ Count int }
 type Alias = other.World
 //schedtest:actor
 func Local(a *schedtest.Actor,w *World){ a.Step("start"); w.Count++ }
 //schedtest:actor
 func Foreign(a *schedtest.Actor,w *Alias){ a.Step("start"); w.Count++ }
 //schedtest:scenario Both Local Foreign
 `,
	})
	err := (Options{}).Generate(dir, filepath.Join(dir, DefaultOutput))
	if err == nil || !strings.Contains(err.Error(), "actors.go:8:") || !strings.Contains(err.Error(), "local") {
		t.Fatal(err)
	}
}

func TestLocalSync(t *testing.T) {
	_, err := compile("actor.go", []byte(`package sync
 import "github.com/loov/schedtest"
 type Once struct{}
 func (Once) Do(f func()){ f(); f() }
 type World struct{ o Once; N int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){ a.Step("start"); w.o.Do(func(){ w.N++ }) }
 `))
	if err == nil || !strings.Contains(err.Error(), "actor.go:7:") || !strings.Contains(err.Error(), "unsupported call") {
		t.Error(err)
	}
	_, err = (Options{Native: "World"}).compile("native.go", []byte(`package sync
 type Mutex struct{}
 func (Mutex) Lock(){}
 type World struct{ mu Mutex }
 func (w *World) Run(){ w.mu.Lock() }
 `))
	if err == nil || !strings.Contains(err.Error(), "no exported methods") {
		t.Error(err)
	}
	_, err = compile("actor.go", []byte(`package sync
 import ("github.com/loov/schedtest"; std "sync")
 type Once = std.Once
 type World struct{ o Once; N int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){ a.Step("start"); w.o.Do(func(){ w.N++ }) }
 `))
	if err != nil {
		t.Error(err)
	}
}
