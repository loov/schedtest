package schedtest

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestIntrinsicTable checks that the intrinsics table, which analysis uses
// to accept calls, matches the names Executor.call and clock execute.
func TestIntrinsicTable(t *testing.T) {
	handled := map[string]bool{}
	cases := map[string]bool{}
	fset := token.NewFileSet()
	for _, file := range []string{"model_call.go", "model_schedule.go", "model_assert.go"} {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "call" && fn.Name.Name != "clock" && fn.Name.Name != "assertion" {
				continue
			}
			// A name counts as handled only where the code dispatches on
			// it: a case label or a comparison with name. Other literals,
			// such as panic text, do not.
			literal := func(x ast.Expr) {
				if lit, ok := x.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					s, _ := strconv.Unquote(lit.Value)
					handled[s] = true
				}
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CaseClause:
					for _, x := range n.List {
						literal(x)
					}
				case *ast.BinaryExpr:
					if n.Op == token.EQL && (isIdent(n.X, "name") || isIdent(n.Y, "name")) {
						literal(n.X)
						literal(n.Y)
					}
				case *ast.SwitchStmt:
					if tag, ok := n.Tag.(*ast.Ident); !ok || tag.Name != "name" {
						return true
					}
					for _, stmt := range n.Body.List {
						for _, x := range stmt.(*ast.CaseClause).List {
							if lit, ok := x.(*ast.BasicLit); ok {
								s, _ := strconv.Unquote(lit.Value)
								cases[s] = true
							}
						}
					}
				}
				return true
			})
		}
	}
	for name := range intrinsics {
		if !handled[name] {
			t.Errorf("intrinsic %s is accepted at load but Executor.call does not handle it", name)
		}
	}
	for name := range cases {
		if _, ok := intrinsics[name]; !ok && strings.Contains(name, ".") {
			t.Errorf("Executor.call handles %s but intrinsic never returns it", name)
		}
	}
}

// TestIntrinsicMethods checks that a method of package strings does not
// pass for the function of the same name.
func TestIntrinsicMethods(t *testing.T) {
	m, err := Compile(func(s *Scenario) { s.Go("", func(a *Actor) { a.Step(strings.Replace("a", "a", "b", 1)) }) })
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range m.model.functions {
		pkg := fn.Prog.ImportedPackage("strings")
		if pkg == nil {
			t.Fatal("strings is not loaded")
		}
		method := fn.Prog.LookupMethod(types.NewPointer(pkg.Type("Replacer").Type()), pkg.Pkg, "Replace")
		if got := intrinsic(method); got != "" {
			t.Fatalf("(*strings.Replacer).Replace runs as %s", got)
		}
		if got := intrinsic(pkg.Func("Replace")); got != "strings.Replace" {
			t.Fatalf("strings.Replace runs as %q", got)
		}
		return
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

// intrinsicOps calls the operation c[0]. When c[1] is empty, it runs in a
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
	cond, rwCond := sync.NewCond(&mu), sync.NewCond(&rw)
	var m sync.Map
	ctx, cancel := context.WithCancel(context.Background())
	stop := context.AfterFunc(ctx, func() {})
	timer, ticker := time.NewTimer(time.Hour), time.NewTicker(time.Hour)
	ch := make(chan int)
	var flag atomic.Bool
	s.Go("", func(a *Actor) {
		op := func() {
			switch c[0] {
			case "close":
				close(ch)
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
				m.Store(1, 1)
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
			case "runtime.Goexit":
				runtime.Goexit()
			case "schedtest.Actor.Step":
				a.Step("inside")
			case "schedtest.Actor.Choose":
				a.Choose("inside", 2)
			case "schedtest.Actor.ChooseNamed":
				a.ChooseNamed("inside", []string{"x", "y"})
			default:
				panic("missing operation")
			}
		}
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

// pureIntrinsic reports whether an intrinsic computes a result, reads for a
// contract or ends the path.
func pureIntrinsic(name string) bool {
	for _, prefix := range []string{"contract.", "testing.", "errors.", "fmt.", "strconv.", "slices.", "syscall.", "trace.", "time.Time.", "time.Duration."} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return strings.HasPrefix(name, "libmodel.") && intrinsics[name]&invisible != 0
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
	for name, use := range intrinsics {
		switch {
		case use&registers != 0 || exempt[name] != "":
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

// TestIntrinsicGaps checks that each intrinsic either lets other actors run
// between an earlier act and itself or has a reason not to. A new entry
// needs a gap in the table, a call to park or a line here. The reference
// executor runs Unlock, Wait and Broadcast through call, where the
// default runs them as fast operations.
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
	for name, use := range intrinsics {
		if use&registers != 0 || pureIntrinsic(name) {
			continue
		}
		if name == "schedtest.History.Begin" {
			continue // needs CompileLinear, see TestCallsBackToBack
		}
		if use&quiet != 0 && joined[name] == "" {
			t.Errorf("%s is quiet, but the program lets others run before it", name)
		}
		gap := use&(gapBefore|gapUnlock|gapCount) != 0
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
		if !gap || use&deferrable == 0 && !slices.Contains([]string{"close", "context.cancel", "context.stop"}, name) {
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
	copied := []string{"errors.Is", "errors.As", "errors.Unwrap", "fmt.Errorf", "fmt.Sprintf", "fmt.Sprintln"}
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
	for name, use := range intrinsics {
		listed := slices.Contains(copied, name) || slices.Contains(stops, name) || use&registers != 0
		if listed == (use&quiet != 0) {
			t.Errorf("%s: mark it quiet if it runs no code of the program and never lets others run, or list it here", name)
		}
	}
}
