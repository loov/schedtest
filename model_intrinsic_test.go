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

func discard(context.Context, context.CancelFunc) {}

//lint:ignore U1000 only the directive of duringContract calls it
func run(op func()) bool { op(); return true }

// contractRegisters registers an actor in a contract that runs in setup.
func contractRegisters(s *Scenario) {
	s.Go("first", func(*Actor) {})
	duringContract(func() { s.Go("second", func(*Actor) {}) })
}

// contractOps calls the operation name in a contract if the actor chooses
// to, and leaves the actor in the same place either way.
func contractOps(s *Scenario, name string) {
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
	s.Go("", func(a *Actor) {
		op := func() {
			switch name {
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
			case "cancel function":
				cancel()
			case "stop function":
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
		if a.Choose("call", 2) == 0 {
			op = func() {}
		}
		duringContract(op)
		op = nil
		a.Step("after")
	})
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
	pure := []string{"contract.", "testing.", "errors.", "fmt.", "strconv.", "slices.", "syscall.", "trace.", "time.Time.", "time.Duration."}
	names := []string{"cancel function", "stop function"}
	for name, use := range intrinsics {
		switch {
		case use&registers != 0 || exempt[name] != "":
		case slices.ContainsFunc(pure, func(prefix string) bool { return strings.HasPrefix(name, prefix) }):
		case strings.HasPrefix(name, "libmodel.") && use&invisible != 0:
		default:
			names = append(names, name)
		}
	}
	if _, err := Compile(contractRegisters); err == nil || !strings.Contains(err.Error(), "registration in contract") {
		t.Errorf("registered an actor in a contract: %v", err)
	}
	for _, name := range names {
		m, err := CompileCase(name, contractOps)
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
			t.Errorf("%s: add it to contractOps or exempt it", name)
		case err == nil && called != none:
			t.Errorf("%s changes the state in a contract", name)
		case err != nil:
			t.Logf("%s: %v", name, err)
		}
	}
}
