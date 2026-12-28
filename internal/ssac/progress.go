package ssac

import (
	"fmt"
	"go/types"
	"strconv"

	"golang.org/x/tools/go/ssa"
)

type namedPredicate struct {
	name  string
	check *body
	cover bool
}

type response struct {
	name       string
	when, then *body
}

// Distinct captured variables can hold the same immutable binding.
// Their reads still pause independently under SharedMemory.
func (b *body) staticCell(fn *ssa.Function, at ssa.Instruction, free *ssa.FreeVar, v ssa.Value) {
	a, ok := v.(*ssa.Alloc)
	if !ok || !a.Heap {
		fail(fn, at, "SharedMemory needs a captured variable")
	}
	if b.staticCells == nil {
		b.staticCells = make(map[ssa.Value]*ssa.Alloc)
	}
	b.staticCells[free] = a
}

func (s *setup) registration(x *ssa.Call, v ssa.Value) *body {
	e, fn := s.emitter, s.root
	b := newBody()
	switch c := v.(type) {
	case *ssa.MakeClosure:
		b.fn = c.Fn.(*ssa.Function)
		for i, v := range c.Bindings {
			if target := s.binding(x, v); target != nil {
				s.captureBinding(b, b.fn.FreeVars[i], target)
				_, param := target.(*ssa.Parameter)
				_, locker := target.(*setupLocker)
				_, callback := target.(*ssa.MakeClosure)
				_, function := target.(*ssa.Function)
				if e.sharedMemory && (param || locker || callback || function || s.records[target] != nil) {
					b.staticCell(fn, x, b.fn.FreeVars[i], v)
				}
				continue
			}
			if r := e.records[v]; r != nil {
				b.records[b.fn.FreeVars[i]] = r
				continue
			}
			if r, ok := s.views.cells[v]; ok {
				b.views[b.fn.FreeVars[i]] = r
				continue
			}
			id, ok := e.fields[v]
			if cell, alloc := v.(*ssa.Alloc); alloc && !ok {
				if _, channel := cell.Type().(*types.Pointer).Elem().(*types.Chan); channel {
					b.staticCell(fn, x, b.fn.FreeVars[i], v)
					continue
				}
			}
			if !ok {
				fail(fn, x, "capture is not a setup allocation")
			}
			b.captures[b.fn.FreeVars[i]] = id
			if e.sharedMemory && (e.tables[id] != nil || e.channels[id] != nil || e.conditions[id] != nil) {
				b.staticCell(fn, x, b.fn.FreeVars[i], v)
			}
		}
	case *ssa.Function:
		b.fn = c
	default:
		fail(fn, x, "need direct actor or check")
	}

	b.site = site(fn, x.Pos())
	b.entryPos = x.Pos()
	return b
}

// Predicates share the invariant planner, including its capture,
// read-only and dependency checks. Only invariants produce violations.
func (e *emitter) addCheck(b *body, predicate bool) *body {
	b.predicate = predicate
	b.suffix = strconv.Itoa(len(e.checks))
	e.checks = append(e.checks, b)
	return b
}

func (b *body) condition() string {
	return fmt.Sprintf("func(s worldSSA)bool{return check%sSSA(&s)}", b.suffix)
}

func (e *emitter) bindConditions() {
	e.bindEntry()
	e.bindChannelHistory()
	e.bindWaitGroupHistory()
	e.bindChoices()
	for _, p := range e.predicates {
		e.line("st.BindSSAPredicate(&m,%q,%s,%t)", p.name, p.check.condition(), p.cover)
	}
	if e.eventually != nil {
		e.line("m.Eventually=%s", e.eventually.condition())
	}
	for _, r := range e.responses {
		e.line("m.Responses=append(m.Responses,st.Response[worldSSA]{Name:%q,When:%s,Then:%s})", r.name, r.when.condition(), r.then.condition())
	}
}
