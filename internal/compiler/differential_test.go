package compiler

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// FuzzActorSchedules compares generated actors with the original Go code so
// neither frame generation nor pruning determines the expected result.
func FuzzActorSchedules(f *testing.F) {
	f.Add(uint8(0), uint8(0))
	f.Add(uint8(3), uint8(2))
	f.Add(uint8(6), uint8(7))
	f.Fuzz(func(t *testing.T, operator, branch uint8) {
		if testing.Short() {
			t.Skip("needs go test and the module cache")
		}
		op := []string{"+", "-", "^", "|", "&", "*"}[operator%6]
		condition := []string{"true", "old == 0", "w.Next == n", "old < w.Next"}[branch%4]
		size := 2
		load, store := "old:=w.Values[n]", "w.Values[n]"
		if branch&4 != 0 {
			size = 67
			load, store = "cell:=&w.Values[n];old:=*cell", "*cell"
		}
		extra := ""
		if operator&4 != 0 {
			extra = "old+=w.bias(n);old+=variant"
		}
		src := fmt.Sprintf(`package probe
 import "github.com/loov/schedtest"
 const variant=11
 const quarter=0.25
 type Buffer struct{Values [%d]int;Next int}
 //schedtest:atomic
 func(w *Buffer)bias(i int)int{if i==0{return 1};return w.Next}

 //schedtest:actor
 func Put(a *schedtest.Actor,w *Buffer){
 n:=a.Choose("choose",2)
 if n<0{return}
 %s
 if !a.Step("write"){return}
 %s
 if %s{%s=old %s (n+int(quarter*4))}
 w.Next=n
 }
 //schedtest:scenario Queue Put*2
 `, size, load, extra, condition, store, op)
		runProbe(t, src, oracle)
	})
}

// runProbe generates code for src and runs test against it in a temporary
// module.
func runProbe(t *testing.T, src, test string) { runProbeVersion(t, "1.26.0", src, test) }

// runProbeVersion is runProbe with the go version of the temporary module.
func runProbeVersion(t *testing.T, version, src, test string) {
	generated, err := compile("actors.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	mod := fmt.Sprintf("module probe\n\ngo %s\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", version, root)
	for name, content := range map[string]string{"go.mod": mod, "actors.go": src, DefaultOutput: string(generated), "probe_test.go": test} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "test", "-mod=mod", "-count=1", ".")
	cmd.Dir = dir
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s\n%s", err, data, src)
	}
}

// FuzzChannelSchedules compares a generated channel scenario with the
// interpreted model of the same Go source. Both must agree on whether some
// schedule breaks the invariant.
func FuzzChannelSchedules(f *testing.F) {
	f.Add(uint8(0), uint8(0))
	f.Add(uint8(1), uint8(1))
	f.Add(uint8(2), uint8(2))
	f.Add(uint8(3), uint8(0))
	f.Fuzz(func(t *testing.T, shape, limit uint8) {
		receive := []string{"x = <-ch", "select{case v := <-ch: x = v\ndefault: x = -1}"}[shape%2]
		src := fmt.Sprintf(`package probe
 import "github.com/loov/schedtest"
 const quarter = 0.25
 const step int = 3
 //schedtest:scenario
 func Pipe(s *schedtest.Scenario){
 ch := make(chan int, %d)
 var got, sent int
 s.Go("send", func(a *schedtest.Actor){ ch <- int(quarter*4); sent++; ch <- step; sent++ })
 s.Go("recv", func(a *schedtest.Actor){
 x := 0
 %s
 got = x
 })
 s.Invariant(func() bool { return got != %d || sent == 2 })
 }
 `, 1+shape/2%2, receive, []int{-1, 1, 3, 7}[limit%4])
		runProbe(t, src, channelOracle)
	})
}

const channelOracle = `package probe
import ("testing";"github.com/loov/schedtest")
func TestPipe(t *testing.T){
 m, err := schedtest.Compile(Pipe)
 if err != nil { t.Fatal(err) }
 _, want := m.Explore(schedtest.Options{})
 _, got := newPipe().Explore(schedtest.Options{})
 if (got == nil) != (want == nil) { t.Fatalf("generated %v, model %v", got, want) }
}
`

const oracle = `package probe
import ("testing";"github.com/loov/schedtest"; "slices")
func TestSchedules(t *testing.T){
 type sample struct{Path string;World Buffer}
 var native,replayed []sample
 var w Buffer
 schedtest.Search(t,func(r *schedtest.Run){
 w=Buffer{}
 for range 2{r.Go(func(a *schedtest.Actor){Put(a,&w)})}
 }, schedtest.Options{Trace:func(p []schedtest.Choice){
 native=append(native,sample{schedtest.Schedule(p),w})
 }})
 m:=newQueue()
 m.Check=func(s queueState)error{w=s.World;return nil}
 m.Replay(t,schedtest.Options{Exhaustive:true,Trace:func(p []schedtest.Choice){
 replayed=append(replayed,sample{schedtest.Schedule(p),w})
 }})
 if len(native)!=24||!slices.Equal(native,replayed){t.Fatal(native,replayed)}
 for _,item:=range native{
 if _,err:=m.Explore(schedtest.Options{Schedule:item.Path});err!=nil||w!=item.World{t.Fatal(err,item,w)}
 }
 newQueue().Test(t,schedtest.Options{Verify: true})
 newQueue().Test(t,schedtest.Options{Compact: true, Audit: true})
}
`

// TestTryLockSchedules checks generated RWMutex try-locks: a writer never
// overlaps a reader, and the search reaches runs where every try-lock
// succeeds and where both writers fail.
func TestTryLockSchedules(t *testing.T) {
	if testing.Short() {
		t.Skip("needs go test and the module cache")
	}
	runProbe(t, `package probe
 import ("sync"; "github.com/loov/schedtest")
 type World struct{ rw sync.RWMutex; Reading, Writing, Count int }
 //schedtest:actor
 func Write(a *schedtest.Actor,w *World){
 ok := (w.rw).TryLock()
 if ok {
 w.Writing++
 a.Step("write")
 w.Writing--
 w.Count++
 w.rw.Unlock()
 }
 }
 //schedtest:actor
 func Read(a *schedtest.Actor,w *World){
 ok := w.rw.TryRLock()
 if ok {
 w.Reading++
 a.Step("read")
 w.Reading--
 ((w).rw).RUnlock()
 }
 }
 //schedtest:scenario Locks Write*2 Read
 `, `package probe
import ("errors";"testing";"github.com/loov/schedtest")
func TestLocks(t *testing.T){
 seen := map[int]bool{}
 m:=newLocks()
 m.Check=func(s locksState)error{
 if s.World.Writing > 0 && s.World.Reading > 0 || s.World.Writing > 1 { return errors.New("overlap") }
 seen[s.World.Count] = true
 return nil
 }
 if _, err := m.Explore(schedtest.Options{}); err != nil { t.Fatal(err) }
 if !seen[0] || !seen[2] { t.Fatal(seen) }
}
`)
}

// TestTryLockSeesHeldLock checks that a try-lock can run after the last
// operation of a critical section and before its unlock, however the actor
// spells the unlock, and that nothing holds the lock afterwards.
func TestTryLockSeesHeldLock(t *testing.T) {
	if testing.Short() {
		t.Skip("needs go test and the module cache")
	}
	var actors, tests strings.Builder
	for i, body := range []string{
		"w.rw.Lock(); w.flag.Store(true); w.rw.Unlock()",
		"w.rw.Lock(); defer w.rw.Unlock(); w.flag.Store(true)",
		"(w.rw).Lock(); defer (w.rw).Unlock(); w.flag.Store(true)",
		"w.rw.RLock(); w.flag.Store(true); w.rw.RUnlock()",
		"w.rw.RLock(); defer w.rw.RUnlock(); w.flag.Store(true)",
		// An early return, a return in a loop and the end of the body.
		"w.rw.Lock(); defer w.rw.Unlock(); w.flag.Store(true); if w.Saw == 0 { return }; w.Saw = 0",
		"w.rw.Lock(); defer w.rw.Unlock(); n := 0; for n < 2 { w.flag.Store(true); n++; if n == 2 { return } }",
		"w.rw.Lock(); defer w.rw.Unlock(); set(a, w)",
		"w.rw.Lock(); defer w.rw.Unlock(); w.mu.Lock(); w.flag.Store(true); w.mu.Unlock()",
	} {
		fmt.Fprintf(&actors, "//schedtest:actor\nfunc Write%[1]d(a *schedtest.Actor, w *World) { %[2]s }\n//schedtest:scenario Gap%[1]d Write%[1]d Read\n", i, body)
		fmt.Fprintf(&tests, "gap(t, newGap%[1]d(), func(s gap%[1]dState) World { return World{Saw: s.World.Saw, Free: s.World.rw == schedtest.RWLockState{}} })\n", i)
	}
	runProbe(t, `package probe
 import ("sync"; "sync/atomic"; "github.com/loov/schedtest")
 type World struct{ mu sync.Mutex; rw sync.RWMutex; flag atomic.Bool; Saw int; Free bool }
 func set(a *schedtest.Actor, w *World) { w.flag.Store(true) }
 //schedtest:actor
 func Read(a *schedtest.Actor,w *World){
 set := w.flag.Load()
 ok := w.rw.TryLock()
 if ok { w.rw.Unlock() }
 if set && !ok { w.Saw = 1 }
 }
 `+actors.String(), `package probe
import ("testing";"github.com/loov/schedtest")
func gap[S comparable](t *testing.T, m schedtest.Plan[S], world func(S) World){
 t.Helper()
 seen := false
 end := m.Terminal
 m.Terminal=func(s S)error{
 if !world(s).Free { t.Error("the actors returned with the lock held") }
 return end(s)
 }
 m.Check=func(s S)error{ seen = seen || world(s).Saw == 1; return nil }
 if _, err := m.Explore(schedtest.Options{}); err != nil { t.Error(err) }
 if !seen { t.Error("no run set the flag and still held the lock") }
 m.Test(t, schedtest.Options{Verify: true})
}
func TestGap(t *testing.T){
`+tests.String()+`}
`)
}

// TestTryLockSeesWaiter checks that a try-lock can run after the last
// operation before Cond.Wait and before the wait releases the lock, for
// both sides of an RWMutex.
func TestTryLockSeesWaiter(t *testing.T) {
	if testing.Short() {
		t.Skip("needs go test and the module cache")
	}
	for _, tt := range []struct{ locker, side string }{{"&w.rw", ""}, {"w.rw.RLocker()", "R"}} {
		runProbe(t, `package probe
 import ("sync"; "sync/atomic"; "github.com/loov/schedtest")
 type World struct{ rw sync.RWMutex; cond sync.Cond; flag atomic.Bool; Done bool; Saw int }
 func (w *World) bind() { w.cond.L = `+tt.locker+` }
 //schedtest:actor
 func Wait(a *schedtest.Actor,w *World){
 w.rw.`+tt.side+`Lock()
 w.flag.Store(true)
 for !w.Done { w.cond.Wait() }
 w.rw.`+tt.side+`Unlock()
 }
 //schedtest:actor
 func Read(a *schedtest.Actor,w *World){
 set := w.flag.Load()
 ok := w.rw.TryLock()
 if ok { w.rw.Unlock() }
 if set && !ok { w.Saw = 1 }
 w.rw.Lock()
 w.Done = true
 w.cond.Broadcast()
 w.rw.Unlock()
 }
 //schedtest:scenario Gap Wait Read
 `, `package probe
import ("testing";"github.com/loov/schedtest")
func TestGap(t *testing.T){
 m:=newGap()
 seen, slept := false, false
 m.Check=func(s gapState)error{
 seen = seen || s.World.Saw == 1 && !s.World.Done
 slept = slept || s.World.cond != 0
 return nil
 }
 if _, err := m.Explore(schedtest.Options{}); err != nil { t.Fatal(err) }
 if !seen || !slept { t.Fatal("set the flag and still held the lock:", seen, "slept:", slept) }
}
`)
	}
}

// TestArrayLength checks that the length of an array stays a typed int in a
// shift, where an untyped constant would take the type of the conversion.
func TestArrayLength(t *testing.T) {
	if testing.Short() {
		t.Skip("needs go test and the module cache")
	}
	runProbe(t, `package probe
 import "github.com/loov/schedtest"
 type World struct{ Arr [3]int; Len, Cap, Str int }
 //schedtest:actor
 func Use(a *schedtest.Actor,w *World){
 a.Step("start")
 n := 7
 w.Len = int(uint8(len(w.Arr)<<n>>n))
 w.Cap = int(uint8((cap(w.Arr)+0)<<n>>n))
 w.Str = int(uint8(len("abc")<<n>>n))
 }
 //schedtest:scenario Lengths Use
 `, `package probe
import ("testing";"github.com/loov/schedtest")
func TestLengths(t *testing.T){
 var native, plan World
 schedtest.Search(t, func(r *schedtest.Run){ r.Go(func(a *schedtest.Actor){ Use(a, &native) }) }, schedtest.Options{Exact: true})
 m := newLengths()
 m.Check = func(s lengthsState) error { plan = s.World; return nil }
 m.Test(t, schedtest.Options{})
 if native != plan || native.Len != 3 { t.Fatal(native, plan) }
}
`)
}

func TestRuneArguments(t *testing.T) {
	if testing.Short() {
		t.Skip("needs go test and the module cache")
	}
	runProbe(t, `package probe
import "github.com/loov/schedtest"
const r='a'
type World struct{}
//schedtest:atomic
func(w *World) Save(v any) { _ = v.(rune) }
//schedtest:actor
func Foo(a *schedtest.Actor,w *World){a.Step("write");w.Save('a');w.Save(r);w.Save(r+1)}
//schedtest:scenario Runes Foo
`, `package probe
import("testing"; "github.com/loov/schedtest")
func TestRun(t *testing.T){
 if _,err:=newRunes().Explore(schedtest.Options{});err!=nil{t.Fatal(err)}
}
`)
}
