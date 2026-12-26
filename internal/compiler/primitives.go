package compiler

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strconv"
	"strings"
)

// syncType returns the field tag for a declaration in sync or
// sync/atomic. An alias of the declaration has the same tag.
func syncType(t types.Type) string {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return ""
	}
	obj := named.Obj()
	pkg := obj.Pkg()
	if pkg == nil || pkg.Path() != "sync" && pkg.Path() != "sync/atomic" || pkg.Scope().Lookup(obj.Name()) != obj {
		return ""
	}
	if named.TypeArgs().Len() == 0 {
		return pkg.Path() + "." + obj.Name()
	}
	if pkg.Path() == "sync" && obj.Name() == "Counter" {
		switch types.Unalias(named.TypeArgs().At(0)) {
		case types.Typ[types.Int64]:
			return "sync.Counter[int64]"
		case types.Typ[types.Uint64]:
			return "sync.Counter[uint64]"
		}
	}
	return ""
}

var primitiveType = map[string]string{
	"sync.OnceFunc":        "bool",
	"sync.RWMutex":         "schedtest.RWLockState",
	"sync.Once":            "bool",
	"sync.WaitGroup":       "schedtest.CounterState",
	"sync/atomic.Bool":     "schedtest.AtomicState[bool]",
	"sync/atomic.Int32":    "schedtest.AtomicInteger[int32]",
	"sync/atomic.Int64":    "schedtest.AtomicInteger[int64]",
	"sync/atomic.Uint32":   "schedtest.AtomicInteger[uint32]",
	"sync/atomic.Uint64":   "schedtest.AtomicInteger[uint64]",
	"sync.Counter[int64]":  "schedtest.CounterValue[int64]",
	"sync.Counter[uint64]": "schedtest.CounterValue[uint64]",
}

// primitive turns the scheduling part of a synchronization operation into a
// gate. WaitGroup decrements stay in the current step, and so do unlocks
// unless the package calls a try-lock. A deferred unlock follows the same rule,
// see function, and so does Cond.Wait for the RWMutex it releases, see
// lowerStmt.
func (p *program) primitive(call *ast.CallExpr, lhs []ast.Expr, next int) (int, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return 0, false
	}
	field, ok := ast.Unparen(sel.X).(*ast.SelectorExpr)
	if !ok || p.identity(field.X) != "w" {
		return 0, false
	}
	typ := syncType(p.typeOf(field))
	if primitiveType[typ] == "" {
		return 0, false
	}
	x := field.Sel.Name
	method := sel.Sel.Name
	i := instruction{site: p.position(call), label: strconv.Quote(x + "." + method), next: next, variants: 1}
	name := "w." + x
	i.stmt = name + "." + method + "()"
	switch typ {
	case "sync.Once":
		if method != "Do" {
			p.fail(call, "expected Once.Do")
		}
		lit, ok := call.Args[0].(*ast.FuncLit)
		if !ok {
			p.fail(call, "expected an inline Once.Do callback")
		}
		start := len(p.code)
		body := p.block(lit.Body, next, next)
		p.oneStep(call, start, "Once callback")
		i.stmt = ""
		i.next = p.emit(instruction{condition: &operand{kind: shared, name: x}, next: next, other: p.emit(instruction{stmt: name + "=true", next: body})})
	case "sync.RWMutex":
		switch method {
		case "Lock":
			i.stmt = name + ".AcquireWrite()"
			i.ready = name + ".CanWrite()"
			i.next = p.emit(i)
			i.ready = ""
			i.stmt = name + ".Request()"
			i.label = strconv.Quote("request " + x)
		case "RLock":
			i.ready = name + ".CanRead()"
		case "RUnlock", "Unlock":
			// Only a try-lock can tell a lock about to be released from a
			// free one, so other plans need no choice before the release.
			if !p.triesLock {
				i.variants = 0
			}
		case "TryLock", "TryRLock":
			i.invoke = p.scalarCall(x+"."+method, call, lhs)
		default:
			p.fail(call, "unsupported RWMutex operation")
		}
	case "sync.WaitGroup":
		switch method {
		case "Wait":
			i.ready = name + ".Ready()"
			i.stmt = ""
		case "Done":
			i.variants = 0
		case "Add":
			i.invoke = p.scalarCall(x+".Add", call, lhs)
		default:
			p.fail(call, "unsupported WaitGroup operation")
		}
	default:
		if !strings.HasPrefix(typ, "sync/atomic.") && !strings.HasPrefix(typ, "sync.Counter[") {
			p.fail(call, fmt.Sprintf("unsupported primitive %s", typ))
		}
		i.invoke = p.scalarCall(x+"."+method, call, lhs)
	}
	return p.emit(i), true
}

// oneStep checks the instructions from start on, the body of a function that
// a sync.Once runs. The generated frame runs a deferred unlock when the
// actor ends, not when the function returns.
func (p *program) oneStep(call *ast.CallExpr, start int, what string) {
	for _, op := range p.code[start:] {
		if op.sync == deferUnlock {
			p.fail(call, what+" cannot use defer")
		}
		if op.gate() || op.sync != notSync || op.invoke != nil {
			p.fail(call, what+" must finish within one step")
		}
	}
}

// callee returns the function a call expression names, if any.
func callee(info types.Info, fun ast.Expr) (*types.Func, bool) {
	id := calleeName(info, fun)
	fn, ok := info.Uses[id].(*types.Func)
	return fn, ok
}

// calleeName returns the identifier that names the function in a call
// expression, or nil.
func calleeName(info types.Info, fun ast.Expr) *ast.Ident {
	switch f := ast.Unparen(fun).(type) {
	case *ast.IndexExpr:
		if info.Types[f.Index].IsType() {
			return calleeName(info, f.X)
		}
	case *ast.IndexListExpr:
		return calleeName(info, f.X)
	case *ast.SelectorExpr:
		return f.Sel
	case *ast.Ident:
		return f
	}
	return nil
}

// onceType returns the snapshot type for a world field bound by
// bindOnces.
func (p *program) onceType(f *types.Var) string {
	results := f.Type().Underlying().(*types.Signature).Results()
	if results.Len() == 0 {
		return "sync.OnceFunc"
	}
	args := []string{"struct{}", "struct{}"}
	for k := range results.Len() {
		t := results.At(k).Type()
		if !sharedType(t) {
			p.fail(p.onces[f.Name()].fn, "OnceValue results must be integers, booleans, strings, or structs and arrays of them")
		}
		args[k] = p.valueName(t)
	}
	return "schedtest.OnceResult[" + args[0] + "," + args[1] + "]"
}

// onceCall lowers a call of a world field bound by bindOnces like an
// inline Once.Do. The function runs in the step that first calls it, and
// its results stay in the world for later calls. tok is the operator that
// assigns them to lhs.
func (p *program) onceCall(call *ast.CallExpr, lhs []ast.Expr, tok token.Token, next int) (int, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || p.identity(sel.X) != "w" || p.onces[sel.Sel.Name].fn == nil {
		return 0, false
	}
	x := sel.Sel.Name
	b := p.onces[x]
	if p.inOnce {
		p.fail(call, "OnceFunc must finish within one step")
	}
	p.inOnce = true
	defer func() { p.inOnce = false }()
	if tok == token.DEFINE {
		tok = token.ASSIGN
	}
	slot := func(name string) *operand {
		return &operand{op: token.PERIOD, x: &operand{kind: shared, name: x}, name: name}
	}
	after := next
	for k := len(lhs) - 1; k >= 0; k-- {
		if id, ok := lhs[k].(*ast.Ident); ok && id.Name == "_" {
			continue
		}
		if !strings.HasPrefix(p.identity(lhs[k]), "f.") {
			p.fail(lhs[k], "capture OnceValue results in locals")
		}
		after = p.emit(instruction{site: p.position(call), target: p.expr(lhs[k]), op: tok, rhs: slot([]string{"V", "W"}[k]), next: after})
	}
	start := len(p.code)
	if b.results > 0 {
		p.onceResults = []*operand{slot("V"), slot("W")}[:b.results]
		defer func() { p.onceResults = nil }()
	}
	var body int
	switch fn := b.fn.(type) {
	case *ast.FuncLit:
		old, had := p.names[b.root]
		p.names[b.root] = "w"
		p.private(fn.Body)
		body = p.block(fn.Body, after, after)
		if had {
			p.names[b.root] = old
		} else {
			delete(p.names, b.root)
		}
	case *ast.SelectorExpr:
		p.onceMethod = p.functions[p.info.Uses[fn.Sel].(*types.Func)]
		body = p.function(p.onceMethod, after)
		p.onceMethod = nil
	}
	p.oneStep(call, start, "OnceFunc")
	done := &operand{kind: shared, name: x}
	if b.results > 0 {
		done = slot("Done")
	}
	set := p.emit(instruction{stmt: done.render(nil) + "=true", next: body})
	return p.emit(instruction{site: p.position(call), label: strconv.Quote(x + "()"), next: p.emit(instruction{condition: done, next: after, other: set}), variants: 1}), true
}

// scalarCall binds the operands and destinations of an operation on a modeled
// scalar.
func (p *program) scalarCall(name string, c *ast.CallExpr, lhs []ast.Expr) *invocation {
	inv := &invocation{name: name}
	for _, a := range c.Args {
		arg := p.expr(a)
		// The operation runs when the gate resumes. Shared state may have
		// changed by then, while locals and constants have not.
		if arg.readsShared() {
			p.fail(a, "capture the shared value in a local before the operation")
		}
		inv.args = append(inv.args, arg)
	}
	for _, dst := range lhs {
		if !strings.HasPrefix(p.identity(dst), "f.") {
			p.fail(dst, "capture the result in a local")
		}
		inv.results = append(inv.results, p.expr(dst))
	}
	return inv
}

// readsShared reports whether evaluating the operand reads shared state.
func (v *operand) readsShared() bool {
	return v != nil && (v.kind == shared || v.x.readsShared() || v.y.readsShared())
}
