package schedtest

import (
	"context"
	"go/constant"
	"go/types"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/tools/go/ssa"
)

// TestIntrinsicMethods checks that a method of package strings does not
// pass for the function of the same name.
func TestIntrinsicMethods(t *testing.T) {
	m, err := Compile(func(s *Scenario) { s.Go("", func(a *Actor) { a.Step(strings.Replace("a", "a", "b", 1)) }) })
	if err != nil {
		t.Fatal(err)
	}
	prog := m.model.functions[0].Prog
	pkg := prog.ImportedPackage("strings")
	if pkg == nil {
		t.Fatal("strings is not loaded")
	}
	method := prog.LookupMethod(types.NewPointer(pkg.Type("Replacer").Type()), pkg.Pkg, "Replace")
	if got := intrinsicOf(method); got != nil {
		t.Fatalf("(*strings.Replacer).Replace runs as %s", got)
	}
	if got := intrinsicOf(pkg.Func("Replace")); !got.is("strings.Replace") {
		t.Fatalf("strings.Replace runs as %v", got)
	}
}

//schedtest:requires run(op)
func duringContract(op func()) {}

//schedtest:requires wg.Count() > 0
func whileBusy(wg *sync.WaitGroup) {}

func discard(context.Context, context.CancelFunc) {}

//lint:ignore U1000 only the directive of duringContract calls it
func run(op func()) bool { op(); return true }

// contractRegisters registers an actor in a contract that runs in setup.
func contractRegisters(s *Scenario) {
	s.Go("first", func(*Actor) {})
	duringContract(func() { s.Go("second", func(*Actor) {}) })
}

// intrinsicOps calls the operation c[0]. c[1] can name a mode other than that
// of an actor or a contract. When c[1] is empty, it runs in a
// contract if the actor chooses to, and leaves the actor in the same place
// either way. Otherwise it follows an atomic store, as a call or a
// deferred call.
func intrinsicOps(s *Scenario, c [2]string) {
	var mu, locked sync.Mutex
	locked.Lock()
	var rw, read, written sync.RWMutex
	read.RLock()
	written.Lock()
	var wg, busy sync.WaitGroup
	busy.Add(1)
	var once sync.Once
	cond, rwCond := sync.NewCond(&locked), sync.NewCond(&rw)
	var m sync.Map
	ctx, cancel := context.WithCancel(context.Background())
	stop := context.AfterFunc(ctx, func() {})
	if c[0] == "context.cancel" && c[1] == "probe" {
		// Probes can cancel, but cannot start a goroutine. The case
		// with a pending callback is covered by TestCanRejectsCallback.
		stop()
	}
	timer, ticker := time.NewTimer(time.Hour), time.NewTicker(time.Hour)
	ch := make(chan int)
	var flag atomic.Bool
	var count atomic.Int64
	names := []string{"x", "y"}
	call := func(a *Actor) {
		switch c[0] {
		case "close":
			close(ch)
		case "atomic.AddInt64":
			count.Add(1)
		case "sync.Mutex.Lock":
			mu.Lock()
		case "sync.Mutex.Unlock":
			locked.Unlock()
		case "sync.Mutex.TryLock":
			mu.TryLock()
		case "sync.RWMutex.Lock":
			rw.Lock()
		case "sync.RWMutex.RLock":
			rw.RLock()
		case "sync.RWMutex.Unlock":
			written.Unlock()
		case "sync.RWMutex.RUnlock":
			read.RUnlock()
		case "sync.RWMutex.TryLock":
			rw.TryLock()
		case "sync.RWMutex.TryRLock":
			rw.TryRLock()
		case "sync.WaitGroup.Go":
			wg.Go(func() {})
		case "sync.WaitGroup.Add":
			wg.Add(1)
		case "sync.WaitGroup.Done":
			busy.Done()
		case "contract.Count":
			whileBusy(&busy)
		case "sync.WaitGroup.Wait":
			wg.Wait()
		case "sync.Once.Do":
			once.Do(func() {})
		case "sync.Cond.Wait":
			cond.Wait()
		case "libmodel.condJoin", "libmodel.condPark":
			rwCond.Wait()
		case "sync.Cond.Signal":
			cond.Signal()
		case "sync.Cond.Broadcast":
			cond.Broadcast()
		case "libmodel.yield":
			m.Load(1)
		case "context.WithCancel":
			discard(context.WithCancel(ctx))
		case "context.WithCancelCause":
			context.WithCancelCause(ctx)
		case "context.WithTimeout":
			discard(context.WithTimeout(ctx, time.Second))
		case "context.WithTimeoutCause":
			context.WithTimeoutCause(ctx, time.Second, nil)
		case "context.WithDeadline":
			discard(context.WithDeadline(ctx, time.Time{}))
		case "context.WithDeadlineCause":
			context.WithDeadlineCause(ctx, time.Time{}, nil)
		case "context.AfterFunc":
			context.AfterFunc(ctx, func() {})
		case "context.cancel":
			cancel()
		case "context.stop":
			stop()
		case "time.NewTimer":
			time.NewTimer(time.Second)
		case "time.After":
			time.After(time.Second)
		case "time.NewTicker":
			time.NewTicker(time.Second)
		case "time.Tick":
			time.Tick(time.Second)
		case "time.AfterFunc":
			time.AfterFunc(time.Second, func() {})
		case "time.Sleep":
			time.Sleep(time.Second)
		case "time.Timer.Stop":
			timer.Stop()
		case "time.Timer.Reset":
			timer.Reset(time.Second)
		case "time.Ticker.Stop":
			ticker.Stop()
		case "time.Ticker.Reset":
			ticker.Reset(time.Second)
		case "runtime.Gosched":
			runtime.Gosched()
		case "schedtest.Scenario.Can":
			s.Can(func() bool { return true })
		case "runtime.Goexit":
			runtime.Goexit()
		case "schedtest.Actor.Step":
			a.Step("inside")
		case "schedtest.Actor.Choose":
			a.Choose("inside", 2)
		case "schedtest.Actor.ChooseNamed":
			a.ChooseNamed("inside", names)
		default:
			panic("missing operation")
		}
	}
	dummy := new(Actor)
	switch c[1] {
	case "setup":
		call(dummy)
	case "invariant":
		s.Invariant(func() bool { call(dummy); return true })
	case "probe":
		s.Invariant(func() bool { s.Can(func() bool { call(dummy); return true }); return true })
	}
	if c[1] == "setup" || c[1] == "invariant" || c[1] == "probe" {
		s.Go("", func(*Actor) {})
		return
	}
	s.Go("", func(a *Actor) {
		op := func() { call(a) }
		if c[1] != "" {
			if c[1] == "defer" {
				op = func() {
					switch c[0] {
					case "close":
						defer close(ch)
					case "sync.Mutex.Lock":
						defer mu.Lock()
					case "sync.Mutex.Unlock":
						defer locked.Unlock()
					case "sync.RWMutex.Unlock":
						defer written.Unlock()
					case "sync.RWMutex.RUnlock":
						defer read.RUnlock()
					case "sync.WaitGroup.Done":
						defer busy.Done()
					case "context.cancel":
						defer cancel()
					case "context.stop":
						defer stop()
					case "time.Timer.Stop":
						defer timer.Stop()
					case "time.Ticker.Stop":
						defer ticker.Stop()
					default:
						panic("missing operation")
					}
				}
			}
			flag.Store(true)
			op()
			op = nil
			a.Step("after")
			return
		}
		if a.Choose("call", 2) == 0 {
			op = func() {}
		}
		duringContract(op)
		op = nil
		a.Step("after")
	})
}

// registers reports whether only setup can call op.
func (op *intrinsic) registers() bool { return op.in[inActor] == fails }

// pureIntrinsic reports whether an intrinsic computes a result, reads for a
// contract or ends the path.
func pureIntrinsic(name string) bool {
	for _, prefix := range []string{"contract.", "testing.", "errors.", "fmt.", "strconv.", "unicode.", "unicode/utf8.", "slices.", "syscall.", "trace.", "strings.", "bits.", "math.", "time.Time.", "time.Duration."} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return strings.HasPrefix(name, "libmodel.") && intrinsics[name].has(invisible)
}

// repeated reports whether the entry of an atomic differs from another one
// only in what it computes.
func repeated(name string) bool {
	return strings.HasPrefix(name, "atomic.") && name != "atomic.AddInt64"
}

// TestIntrinsicReadOnly checks that no intrinsic changes anything when a
// contract calls it. A call either fails the contract or leaves the state
// that no call at all leaves.
func TestIntrinsicReadOnly(t *testing.T) {
	// The rest needs a reason not to appear in contractOps.
	exempt := map[string]string{
		"sync.Pool.Put":              "panics in a check",
		"sync.Pool.Get":              "panics in a check",
		"schedtest.Scenario.Can":     "runs on a copy of the state",
		"schedtest.History.Begin":    "Executor.Store refuses the write",
		"schedtest.History.End":      "Executor.Store refuses the write",
		"sync.NewCond":               "allocates",
		"context.Background":         "computes a result",
		"context.TODO":               "computes a result",
		"context.WithValue":          "allocates",
		"context.WithoutCancel":      "allocates",
		"context.Cause":              "reads",
		"schedtest.Scenario.Waiters": "reads",
		"schedtest.Actor.Index":      "reads",
		"schedtest.Actor.Fatal":      "fails the contract",
		"schedtest.Actor.Fatalf":     "fails the contract",
		"time.Now":                   "reads",
		"time.Since":                 "reads",
		"time.Until":                 "reads",
	}
	var names []string
	for name, op := range intrinsics {
		switch {
		case op.registers() || exempt[name] != "" || repeated(name):
		case pureIntrinsic(name):
		default:
			names = append(names, name)
		}
	}
	if _, err := Compile(contractRegisters); err == nil || !strings.Contains(err.Error(), "registration in contract") {
		t.Errorf("registered an actor in a contract: %v", err)
	}
	for _, name := range names {
		m, err := CompileCase([2]string{name}, intrinsicOps)
		if err != nil {
			t.Fatal(err)
		}
		state := m.Resume(m.Initial, Choice{Actor: 0})
		none := m.Resume(state, Choice{Actor: 0, Variant: 0})
		if err := m.Check(none); err != nil {
			t.Fatal(err)
		}
		called := m.Resume(state, Choice{Actor: 0, Variant: 1})
		switch err := m.Check(called); {
		case err != nil && strings.Contains(err.Error(), "missing operation"):
			t.Errorf("%s: add it to intrinsicOps or exempt it", name)
		case err == nil && called != none:
			t.Errorf("%s changes the state in a contract", name)
		case err != nil:
			t.Logf("%s: %v", name, err)
		}
	}
}

// TestIntrinsicWrites checks that each intrinsic counts for the lane scan as one
// that stores in everything that its arguments lead to, or has a reason not to.
func TestIntrinsicWrites(t *testing.T) {
	const (
		fresh    = "stores only in what it allocates"
		reads    = "only reads"
		contexts = "stores only in words of the model behind a context"
		history  = "stores only in the history"
	)
	none := map[string]string{
		"context.cancel": contexts, "context.stop": contexts, "context.AfterFunc": contexts,
		"context.WithCancel": contexts, "context.WithCancelCause": contexts,
		"context.WithTimeout": contexts, "context.WithTimeoutCause": contexts,
		"context.WithDeadline": contexts, "context.WithDeadlineCause": contexts,
		"context.WithValue": fresh, "context.WithoutCancel": fresh, "context.Cause": reads,
		"contract.check": reads, "contract.begin": reads, "contract.Held": reads, "contract.RHeld": reads,
		"contract.MutexLocked": reads, "contract.RWMutexLocked": reads, "contract.Readers": reads,
		"contract.Count": reads, "contract.Done": reads, "contract.Waiters": reads,
		"sync.NewCond": fresh, "slices.Grow": fresh, "trace.End": reads, "libmodel.newTask": fresh,
		"errors.New": fresh, "errors.Join": fresh, "errors.Unwrap": reads, "errors.Is": reads, "fmt.Errorf": fresh, "syscall.Errno.Is": reads,
		"libmodel.customOperand": reads, "libmodel.errorChildren": fresh, "libmodel.sameError": reads, "libmodel.hash": reads, "libmodel.errorf": fresh,
		"schedtest.Scenario.Waiters": reads, "schedtest.Scenario.Can": "runs on a copy of the state",
		"schedtest.History.Begin": history, "schedtest.History.End": history,
		"schedtest.Actor.ChooseNamed": reads,
	}
	first := map[string]string{"sync.Pool.Put": "keeps the other argument as it is"}
	second := map[string]string{"errors.As": "the target", "libmodel.asBuiltin": "the target", "libmodel.assignError": "the target"}
	for name, op := range intrinsics {
		want := [2]bool{none[name] == "" && second[name] == "", none[name] == "" && first[name] == ""}
		switch {
		case op.has(computes | computesPlain):
			want = [2]bool{}
		case strings.HasPrefix(name, "atomic."):
			want = [2]bool{!strings.HasPrefix(name, "atomic.Load"), false}
		}
		if got := [2]bool{op.writes(0), op.writes(1)}; got != want {
			t.Errorf("%s stores through its first two arguments: %v, want %v", name, got, want)
		}
	}
}

// TestIntrinsicModes checks that each intrinsic does in each mode what its
// entry says. TestIntrinsicGaps covers what lets other actors run.
func TestIntrinsicModes(t *testing.T) {
	const allocates = "fails in an invariant like any allocation"
	untested := map[string]string{
		"sync.Pool.Put":           "needs ModelConfig.Pools",
		"sync.Pool.Get":           "needs ModelConfig.Pools",
		"schedtest.History.Begin": "needs CompileLinear",
		"schedtest.History.End":   "needs CompileLinear",
		"libmodel.condJoin":       "the Unlock of the Locker runs first",
		"libmodel.condPark":       "the Unlock of the Locker runs first",
		"sync.NewCond":            allocates,
		"context.WithValue":       allocates,
		"context.WithoutCancel":   allocates,
	}
	outcome := func(name, where string) (msg string, ok bool) {
		m, err := CompileCase([2]string{name, where}, intrinsicOps)
		if err == nil {
			// An invariant runs after each step.
			state := m.Resume(m.Initial, Choice{Actor: 0})
			if where == "" {
				state = m.Resume(state, Choice{Actor: 0, Variant: 1})
			}
			err = m.Check(state)
		}
		if err != nil {
			msg = err.Error()
		}
		return msg, !strings.Contains(msg, "missing operation")
	}
	for name, op := range intrinsics {
		if op.has(spawnable) && op.in[inActor] == parks {
			t.Errorf("%s parks, so a go statement cannot start with it", name)
		}
		for m, where := range []string{inActor: "actor", inSetup: "setup", inInvariant: "invariant", inProbe: "probe", inContract: ""} {
			how := op.in[m]
			if how == asAround && mode(m) == inContract {
				how = op.in[inActor]
			}
			if how == 0 || how == asAround {
				t.Errorf("%s: say in the table what it does in mode %d", name, m)
				continue
			}
			if how == refuses && op.refusal == "" {
				t.Errorf("%s: no text for the refusal in mode %d", name, m)
			}
			if mode(m) == inActor || op.in == anywhere || untested[name] != "" || op.registers() || pureIntrinsic(name) || repeated(name) {
				continue
			}
			msg, ok := outcome(name, where)
			if !ok {
				t.Errorf("%s: add it to intrinsicOps", name)
				continue
			}
			want := ""
			switch how {
			case parks:
				want = "scheduling point"
			case refuses:
				want, _, _ = strings.Cut(op.refusal, "%s")
			case fails:
				if msg == "" || strings.Contains(msg, "scheduling point") {
					t.Errorf("%s in mode %d gives %q, want a failure", name, m, msg)
				}
				continue
			}
			if (msg == "") != (want == "") || !strings.Contains(msg, want) {
				t.Errorf("%s in mode %d gives %q, want %q", name, m, msg, want)
			}
		}
	}
}

// TestIntrinsicGaps checks that each intrinsic either lets other actors run
// between an earlier act and itself or has a reason not to. A new entry
// needs a gap in the table, a call to park or a line here. The reference
// executor evaluates the operands in call, where the default has operands
// of a fast operation.
func TestIntrinsicGaps(t *testing.T) {
	for name, mode := range map[string]ModelMode{"optimized": ModelOptimized, "reference": ModelReference} {
		t.Run(name, func(t *testing.T) { intrinsicGaps(t, ModelConfig{Mode: mode}) })
	}
}

func intrinsicGaps(t *testing.T, cfg ModelConfig) {
	const (
		reads  = "reads in the step of the earlier act, see docs/model.md"
		clock  = "reads the clock like time.Now, and nobody else has the timer yet"
		parent = "a cancel of the parent right after it has the same effect as one before it"
	)
	joined := map[string]string{
		"runtime.Goexit":             "ends the actor",
		"schedtest.Actor.Fatal":      "ends the path",
		"schedtest.Actor.Fatalf":     "ends the path",
		"schedtest.Actor.Index":      "never changes",
		"schedtest.Scenario.Waiters": reads,
		"schedtest.Scenario.Can":     reads,
		"schedtest.History.End":      "ending a call earlier only orders it before more calls",
		"sync.Pool.Get":              "parks with ReusePools and is private without",
		"sync.Pool.Put":              "parks with ReusePools and is private without",
		"sync.NewCond":               "allocates",
		"context.Background":         "never changes",
		"context.TODO":               "never changes",
		"context.WithValue":          "allocates",
		"context.WithoutCancel":      "allocates",
		"context.Cause":              reads,
		"context.WithCancel":         parent,
		"context.WithCancelCause":    parent,
		"context.AfterFunc":          parent,
		"context.WithTimeout":        clock,
		"context.WithTimeoutCause":   clock,
		"context.WithDeadline":       clock,
		"context.WithDeadlineCause":  clock,
		"time.NewTimer":              clock,
		"time.After":                 clock,
		"time.NewTicker":             clock,
		"time.Tick":                  clock,
		"time.AfterFunc":             clock,
		"time.Now":                   reads,
		"time.Since":                 reads,
		"time.Until":                 reads,
	}
	// after returns the gate where the step with the atomic store ends, or
	// ok false when intrinsicOps does not know the operation.
	after := func(name, where string) (gate string, ok bool) {
		m, err := CompileCaseWithConfig(cfg, [2]string{name, where}, intrinsicOps)
		if err != nil {
			t.Fatal(err)
		}
		state := m.Resume(m.Initial, Choice{Actor: 0})
		state = m.Resume(state, Choice{Actor: 0})
		if err := m.Check(state); err != nil {
			if strings.Contains(err.Error(), "missing operation") {
				return "", false
			}
			t.Fatalf("%s: %v", name, err)
		}
		gate, _ = m.Offer(state, 0)
		return gate, true
	}
	for name, op := range intrinsics {
		if op.gap == 0 {
			t.Errorf("%s: say in the table whether it needs a gap", name)
		}
		if op.registers() || pureIntrinsic(name) || repeated(name) {
			continue
		}
		if name == "schedtest.History.Begin" {
			continue // needs CompileLinear, see TestCallsBackToBack
		}
		if op.has(quiet) && joined[name] == "" {
			t.Errorf("%s is quiet, but the program lets others run before it", name)
		}
		gap := op.gap != noGap
		if gap && joined[name] != "" {
			t.Errorf("%s has both a gap and a reason not to have one", name)
		}
		want := name[strings.IndexByte(name, '.')+1:]
		gate, ok := after(name, "call")
		switch stays := gate == "after" || gate == ""; {
		case !ok && joined[name] == "":
			t.Errorf("%s: add it to intrinsicOps or say why it needs no gap", name)
		case ok && stays != (joined[name] != ""):
			t.Errorf("%s: the step before it ends at %q, but the reason to stay in the step is %q", name, gate, joined[name])
		case gap && gate != want:
			t.Errorf("%s: the step before it ends at %q, want %q", name, gate, want)
		}
		if !gap || !op.has(deferrable) {
			continue
		}
		if gate, _ := after(name, "defer"); gate != want {
			t.Errorf("deferred %s: the step before it ends at %q, want %q", name, gate, want)
		}
	}
}

// TestHashPanic checks that hash rewords only the panic of an uncomparable
// key and passes on a failure of the interpreter.
func TestHashPanic(t *testing.T) {
	defer func() {
		if _, ok := recover().(runtime.Error); !ok {
			t.Error("lost the panic of a word without a box")
		}
	}()
	(&Executor{image: &image{program: &program{}}}).hash(-stackBase - 1)
}

// TestIntrinsicQuiet checks that each call that lets no other actor run before
// it is quiet or runs methods of the program in a copy that directiveParks
// follows. A call that is neither counts as one that lets others run, which is
// right for those that park. A new one needs a line here or the flag.
func TestIntrinsicQuiet(t *testing.T) {
	copied := []string{"errors.Is", "errors.As", "errors.Unwrap", "fmt.Errorf", "fmt.Sprintf", "fmt.Sprint", "fmt.Sprintln"}
	stops := []string{
		"close", "context.cancel", "context.stop", "runtime.Gosched",
		"runtime.Goexit", "libmodel.yield", "libmodel.condJoin", "libmodel.condPark",
		"schedtest.Actor.Fatal", "schedtest.Actor.Fatalf", "sync.Pool.Put", "sync.Pool.Get",
		"schedtest.Scenario.Can", "sync.WaitGroup.Go", "sync.WaitGroup.Add", "sync.WaitGroup.Done",
		"sync.WaitGroup.Wait", "sync.Once.Do", "sync.RWMutex.RLock", "sync.RWMutex.Lock",
		"sync.RWMutex.RUnlock", "sync.RWMutex.Unlock", "sync.RWMutex.TryLock", "sync.RWMutex.TryRLock",
		"sync.Mutex.TryLock", "sync.Mutex.Lock", "sync.Mutex.Unlock", "sync.Cond.Wait",
		"sync.Cond.Broadcast", "sync.Cond.Signal", "context.AfterFunc", "context.WithCancel",
		"context.WithCancelCause", "context.WithTimeout", "context.WithTimeoutCause", "context.WithDeadline",
		"context.WithDeadlineCause", "time.NewTimer", "time.After", "time.NewTicker",
		"time.Tick", "time.Ticker.Reset", "time.Ticker.Stop", "time.Sleep",
		"time.AfterFunc", "time.Timer.Reset", "time.Timer.Stop", "schedtest.History.Begin",
		"schedtest.History.End", "schedtest.Actor.Step", "schedtest.Actor.Choose", "schedtest.Actor.ChooseNamed",
	}
	for name, op := range intrinsics {
		listed := slices.Contains(copied, name) || slices.Contains(stops, name) || op.registers() || strings.HasPrefix(name, "atomic.")
		if listed == op.has(quiet) {
			t.Errorf("%s: mark it quiet if it runs no code of the program and never lets others run, or list it here", name)
		}
	}
}

// handlers returns the SSA value of the handler of each operation in the
// intrinsics table. The last value stands for an entry without a constant name.
func handlers(t *testing.T) map[string][]ssa.Value {
	t.Helper()
	m, err := Compile(func(s *Scenario) { s.Go("", func(a *Actor) { a.Step("") }) })
	if err != nil {
		t.Fatal(err)
	}
	fn := m.model.functions[0]
	buildPackage(fn)
	table := fn.Pkg.Var("intrinsics")
	entry := fn.Pkg.Type("intrinsic").Type().(*types.Named)
	values := map[string][]ssa.Value{}
	for _, member := range fn.Pkg.Members {
		init, ok := member.(*ssa.Function)
		if !ok || init.Signature.Recv() != nil || !slices.ContainsFunc(init.Blocks, func(b *ssa.BasicBlock) bool {
			return slices.ContainsFunc(b.Instrs, func(ins ssa.Instruction) bool { x, ok := ins.(*ssa.Store); return ok && x.Addr == table })
		}) {
			continue
		}
		for _, block := range init.Blocks {
			for _, ins := range block.Instrs {
				set, ok := ins.(*ssa.MapUpdate)
				if !ok || !types.Identical(set.Value.Type(), types.NewPointer(entry)) {
					continue
				}
				name := ""
				if key, ok := set.Key.(*ssa.Const); ok {
					name = constant.StringVal(key.Value)
				}
				values[name] = append(values[name], set.Value)
				made, ok := set.Value.(*ssa.Alloc)
				if !ok {
					continue // a call of register
				}
				for _, use := range *made.Referrers() {
					if field, ok := use.(*ssa.FieldAddr); ok && pointed(field).Name() == "run" {
						for _, use := range *field.Referrers() {
							values[name] = append(values[name], use.(*ssa.Store).Val)
						}
					}
				}
			}
		}
	}
	return values
}

// TestIntrinsicCode checks that the table names every operation whose handler can
// reach Executor.invoke, which runs a function of the program.
func TestIntrinsicCode(t *testing.T) {
	invokes := func(from ssa.Value) bool {
		seen := map[ssa.Value]bool{}
		var walk func(v ssa.Value) bool
		walk = func(v ssa.Value) bool {
			if v == nil || seen[v] {
				return false
			}
			seen[v] = true
			var code []ssa.Instruction
			switch x := v.(type) {
			case *ssa.Function:
				if x.Name() == "invoke" && x.Signature.Recv() != nil {
					return true
				}
				if x.Pkg != nil && x.Pkg.Pkg.Name() != "schedtest" {
					return false
				}
				for _, block := range x.Blocks {
					code = append(code, block.Instrs...)
				}
			case ssa.Instruction:
				code = []ssa.Instruction{x}
			}
			return slices.ContainsFunc(code, func(ins ssa.Instruction) bool {
				_, call := v.(*ssa.Function)
				return slices.ContainsFunc(operandsOf(ins), func(op ssa.Value) bool {
					// The code of a function only matters for what it refers to.
					_, fn := op.(*ssa.Function)
					return (fn || !call) && walk(op)
				})
			})
		}
		return walk(from)
	}
	// The scheduler starts the function when the time comes.
	later := []string{"time.AfterFunc"}
	found := handlers(t)
	if len(found) < 100 || len(found[""]) == 0 {
		t.Fatalf("found %d entries of the table", len(found))
	}
	for name, values := range found {
		runs := slices.ContainsFunc(values, invokes)
		if name == "" {
			if runs {
				t.Error("an entry without a constant name runs code of the program")
			}
			continue
		}
		op := intrinsics[name]
		if op.registers() {
			continue // no actor can call it
		}
		if want := runs || slices.Contains(later, name); want != (op.code != noCode) {
			t.Errorf("%s runs code of the program: %v, but the table has code %d", name, want, op.code)
		}
	}
	for name, op := range intrinsics {
		if op.code != noCode && found[name] == nil {
			t.Errorf("no handler found for %s", name)
		}
	}
}
