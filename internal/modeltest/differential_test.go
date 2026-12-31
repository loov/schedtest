package modeltest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

// compare matches visible steps across runners. The model also schedules
// function entry, lock acquisition and wakeups, so raw schedules can differ.
func compare(t *testing.T, setup func(*schedtest.Scenario), want string, deadline time.Duration) {
	t.Helper()
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	var traces map[string]bool
	opts := schedtest.Options{Exhaustive: true, Trace: func(path []schedtest.Choice) {
		var trace string
		for _, c := range path {
			if strings.HasPrefix(c.Label, "out/") {
				trace += fmt.Sprintf("%d:%s ", c.Actor, c.Label)
			}
		}
		traces[trace] = true
	}}
	traces = map[string]bool{}
	_, nativeErr := native.Explore(t, func(s *schedtest.Scenario) {
		setup(s)
		if deadline > 0 {
			start := time.Now()
			s.Delay = func() time.Duration { return deadline - time.Since(start) }
		}
	}, opts)
	native := traces
	traces = map[string]bool{}
	_, modelErr := m.Explore(opts)
	if want != "" {
		for _, err := range []error{nativeErr, modelErr} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %q, got %v", want, err)
			}
		}
		return
	}
	if nativeErr != nil || modelErr != nil {
		t.Fatalf("native %v, copied %v", nativeErr, modelErr)
	}
	if len(native) == 0 || native[""] || deadline > 0 && len(native) != 2 {
		t.Fatal("missing observations")
	}
	for path := range native {
		if !traces[path] {
			t.Fatalf("native trace %q missing from %v", path, traces)
		}
	}
}

// handoff records whether the consumer finds the queue empty or receives the
// producer's value.
func handoff(s *schedtest.Scenario) {
	q := &queue{mu: new(sync.Mutex)}
	q.ready.L = q.mu
	s.Go("consumer", func(a *schedtest.Actor) {
		a.Step("start")
		v, err := q.pop()
		if err == errEmpty && v == 0 {
			a.Step("out/empty")
		} else if err == nil && v == 1 {
			a.Step("out/one")
		} else {
			panic("pop")
		}
	})
	s.Go("producer", func(a *schedtest.Actor) {
		n := a.Choose("item", 2)
		q.mu.Lock()
		defer q.mu.Unlock()
		q.data = []int{n}
		q.ready.Signal()
	})
}

// timerStatus exposes timer state changes as steps both runners can observe.
func timerStatus(s *schedtest.Scenario) {
	s.Go("clock", func(a *schedtest.Actor) {
		a.Step("start")
		timer := time.AfterFunc(time.Hour, func() { panic("stopped timer ran") })
		if !timer.Stop() || timer.Reset(time.Hour) || !timer.Stop() {
			panic("timer status")
		}
		a.Step("out/stopped")
	})
}

// timerExpiry races the clock callback against an actor observing the
// protected flag.
func timerExpiry(s *schedtest.Scenario) {
	var fired bool
	var mu sync.Mutex
	time.AfterFunc(time.Second, func() { mu.Lock(); fired = true; mu.Unlock() })
	s.Go("watch", func(a *schedtest.Actor) {
		a.Step("start")
		mu.Lock()
		done := fired
		mu.Unlock()
		if done {
			a.Step("out/expired")
		} else {
			a.Step("out/pending")
		}
	})
}

// broken splits each writer's increment to expose a lost update.
func broken(s *schedtest.Scenario) {
	var count, writes int
	s.Group("writer", 2, func(a *schedtest.Actor) {
		a.Step("read")
		old := count
		a.Step("write")
		count = old + 1
		writes++
	})
	s.Invariant(func() bool { return count == writes })
}

// TestDifferential compares observable schedules and failures for handoff,
// clock and counter scenarios.
func TestDifferential(t *testing.T) {
	compare(t, handoff, "", 0)
	compare(t, timerStatus, "", 0)
	compare(t, timerExpiry, "", time.Second)
	compare(t, broken, "invariant", 0)
}

// FuzzIntegerSchedules uses the Go compiler as an independent reference and
// compares each schedule's two user steps and eight result bits. op picks
// the operator, the operand type and for shifts whether the count is
// unsigned or int, k the second operand.
func FuzzIntegerSchedules(f *testing.F) {
	f.Add(uint8(2), uint8(7))
	f.Add(uint8(5), uint8(18))
	f.Add(uint8(6), uint8(0))     // uint8 /
	f.Add(uint8(9+12), uint8(3))  // int8 >>
	f.Add(uint8(8+24), uint8(40)) // uint32 <<
	f.Add(uint8(10+12), uint8(5)) // int8 min
	f.Add(uint8(8+36), uint8(70)) // uint8 << int
	f.Add(uint8(9+48), uint8(9))  // int8 >> int
	f.Fuzz(func(t *testing.T, op, k uint8) {
		t.Parallel()
		root, err := filepath.Abs("../..")
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		typ := []string{"uint8", "int8", "uint32"}[op/12%3]
		var expr string
		switch operator := []string{"+", "-", "^", "|", "&", "*", "/", "%", "<<", ">>", "min", "max"}[op%12]; operator {
		case "/", "%":
			expr = "x " + operator + " T(kv|1)"
		case "<<", ">>":
			expr = "x " + operator + " kv"
			if op/36%2 == 1 {
				expr = "x " + operator + " int(kv)"
			}
		case "min", "max":
			expr = operator + "(x, T(kv))"
		default:
			expr = "x " + operator + " T(kv)"
		}
		src := fmt.Sprintf(probe, typ, k, expr, 1+op%3, 1+k%3, 2+k%4)
		mod := fmt.Sprintf("module probe\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root)
		sums, err := os.ReadFile("../../go.sum")
		if err != nil {
			t.Fatal(err)
		}
		for path, data := range map[string]string{"go.mod": mod, "go.sum": string(sums), "probe_test.go": src} {
			if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.CommandContext(t.Context(), "go", "test", "-mod=mod", "-count=1", "-json", "-run=^(TestTimed|TestProbe)$", ".")
		cmd.Dir = dir
		cmd.Env = moduleEnv(cmd)
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s\n%s", err, data, src)
		}
		if missing := missingPass(data, "TestTimed", "TestProbe"); missing != "" {
			t.Fatalf("%s did not pass\n%s\n%s", missing, data, src)
		}
	})
}

const probe = `package probe
import "github.com/loov/schedtest/native"
import ("testing";"maps";"strconv";"sync";"time";"github.com/loov/schedtest")
type T = %s
func calc(x T)(y T){
 defer func(){y++}()
 kv:=uint8(%d)
 r:=%s
 if strconv.Itoa(int(x))<strconv.Itoa(int(kv)){r^=2}
 return r
}
func setup(s *schedtest.Scenario){
 buf:=make([]T,3)
 alias:=buf[1:]
 s.Group("worker",2,func(a *schedtest.Actor){
  i:=a.Choose("read",2)
  p:=&alias[i]
  old:=*p
  a.Step("write")
  *p=calc(old+T(i))
 })
 s.Go("observe",func(a *schedtest.Actor){
  a.Step("sample")
  v:=buf[1]^buf[2]
  label:=""
  for range 8{if v&1==0{label+="0"}else{label+="1"};v>>=1}
  a.Step(label)
 })
}
func timed(s *schedtest.Scenario){
 var mu sync.Mutex
 c:=sync.NewCond(&mu)
 var data []T
 delay:=time.Duration(%d)
 timer:=time.AfterFunc(delay,func(){
  mu.Lock()
  defer mu.Unlock()
  data=make([]T,%d)
  data[0]=calc(1)
  c.Broadcast()
 })
 s.Go("reset",func(*schedtest.Actor){
  time.Sleep(time.Duration(%d))
  timer.Reset(delay)
 })
 s.Go("read",func(*schedtest.Actor){
  mu.Lock()
  defer mu.Unlock()
  for data==nil{c.Wait()}
  if data[0]!=calc(1){panic("changed")}
 })
}
func TestTimed(t *testing.T){ schedtest.Run(t,checkTimed) }
func checkTimed(t *testing.T){
 m,err:=(schedtest.ModelConfig{Mode: schedtest.ModelCompare}).Compile(timed)
 if err!=nil{t.Fatal(err)}
 if st,err:=m.Explore(schedtest.Options{});err!=nil||!st.Complete||st.Runs==0{t.Fatal(st,err)}
}
func TestProbe(t *testing.T){ schedtest.Run(t,checkProbe) }
func checkProbe(t *testing.T){
 m,err:=schedtest.Compile(setup);if err!=nil{t.Fatal(err)}
 traces:=map[string]bool{}
 opts:=schedtest.Options{Exhaustive:true,Trace:func(path []schedtest.Choice){
  var key string
  for _,c:=range path{if c.Label=="read"||c.Label=="write"||c.Label=="sample" {key+=string(rune('a'+c.Actor*2+c.Variant))}else if len(c.Label)==8{key+=c.Label}}
  traces[key]=true
 }}
 if st,err:=native.Explore(t,setup,opts);err!=nil||!st.Complete||len(traces)==0||traces[""]{t.Fatal("native",st,err,traces)}
 want:=traces;traces=map[string]bool{}
 if st,err:=m.Explore(opts);err!=nil||!st.Complete||len(traces)==0||traces[""]{t.Fatal("model",st,err,traces)}
 if !maps.Equal(want,traces){t.Fatalf("native %%d, model %%d",len(want),len(traces))}
}`

// TestPlainActors compares native actor schedules with the extra suspension
// points in the model.
func TestPlainActors(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var mu sync.Mutex
		var n int
		s.Group("add", 2, func(*schedtest.Actor) {
			mu.Lock()
			defer mu.Unlock()
			n++
		})
		s.Go("check", func(*schedtest.Actor) {
			mu.Lock()
			defer mu.Unlock()
			if n > 2 {
				panic("too many increments")
			}
		})
	}
	native := native.Check(t, setup, schedtest.Options{})
	if native.Runs != 6 {
		t.Fatal(native)
	}
	copied := schedtest.ModelConfig{}.Check(t, setup, schedtest.Options{Verify: true})
	if !copied.Complete || copied.Steps <= native.Steps {
		t.Fatal(copied)
	}
}

// TestUnnamed checks that actors with empty labels get stable names based on
// registration order.
func TestUnnamed(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {})
		s.Go("", func(a *schedtest.Actor) { a.Step("write") })
	}
	if got := native.Check(t, setup, schedtest.Options{}); got.Runs != 3 {
		t.Fatal(got)
	}
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"actor0", "actor1"} {
		if label, _ := m.Offer(m.Initial, i); label != want {
			t.Fatal(label)
		}
	}
}
