package compiler

import (
	"fmt"
	"go/ast"
	"strconv"
	"strings"
)

var primitiveType = map[string]string{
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
// gate. Unlocks and WaitGroup decrements stay in the current step.
func (p *program) primitive(call *ast.CallExpr, lhs []ast.Expr, next int) (int, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return 0, false
	}
	field, ok := sel.X.(*ast.SelectorExpr)
	if !ok || p.identity(field.X) != "w" {
		return 0, false
	}
	typ := p.typeOf(field).String()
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
		for _, op := range p.code[start:] {
			if op.gate() || op.method != "" || op.invoke != nil {
				p.fail(call, "Once callback must finish within one step")
			}
		}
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
			i.variants = 0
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
