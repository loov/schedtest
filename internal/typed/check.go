package typed

import (
	"fmt"
	"go/types"
	"path/filepath"
	"slices"
	"strings"

	codegen "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

type condition uint8

const (
	invariantCheck condition = iota
	predicateCheck
	coverCheck
	eventualCheck
	triggerCheck
	responseCheck
)

func (k condition) predicate() bool { return k == predicateCheck || k == coverCheck }

type check struct {
	closure
	name, site string
	kind       condition
}

// A check runs in the caller's snapshot. It may read cells, but it
// cannot write, pause or spin. Validate all branches before emission.
func (s *initializer) addCheck(call *ssa.Call, body closure, kind condition) error {
	pos := call.Parent().Prog.Fset.Position(call.Pos())
	item := check{closure: body, kind: kind, site: fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)}
	args := call.Call.Args
	switch kind {
	case predicateCheck, coverCheck, responseCheck:
		item.name, _ = literal(s.known(args[1]))
		if item.name == "" {
			return at(call.Parent(), call.Pos(), "need a nonempty condition name")
		}
	}
	for _, old := range s.checks {
		if kind == eventualCheck && old.kind == eventualCheck {
			return at(call.Parent(), call.Pos(), "multiple eventual conditions")
		}
		if kind.predicate() && old.kind.predicate() && item.name == old.name {
			return at(call.Parent(), call.Pos(), "duplicate predicate")
		}
	}
	if kind == responseCheck {
		trigger := s.value(args[2])
		if trigger == nil || trigger.body.fn == nil {
			return at(call.Parent(), call.Pos(), "need a known response trigger")
		}
		s.checks = append(s.checks, check{closure: trigger.body, kind: triggerCheck})
	}
	s.checks = append(s.checks, item)
	return nil
}

func (c *compiler) checkCall(x *ssa.Call, target *ssa.Function) error {
	args := x.Call.Args
	if c.linked && len(args) == 1 && target.Object() != nil {
		if v := c.cells[args[0]]; v != nil && v.locker != nil {
			switch target.Object() {
			case c.cond.wait, c.cond.signal, c.cond.broadcast:
				c.misuse(x, "condition operation in read-only check")
				return nil
			}
		}
	}
	results := target.Signature.Results()
	if functionPackage(target) != c.pkg || len(target.FreeVars) != 0 || len(target.Params) != len(args) || target.Signature.Variadic() || results.Len() > 1 || results.Len() == 1 && !types.Identical(x.Type(), types.Typ[types.Bool]) {
		return at(x.Parent(), x.Pos(), "need a local check with a boolean or no result")
	}
	for i, p := range target.Params {
		if scalar(p.Type()) {
			continue
		}
		v := c.cells[args[i]]
		if _, ok := p.Type().Underlying().(*types.Pointer); !ok || v == nil || v.indexValue != nil || c.cells[p] != nil && c.cells[p] != v {
			return at(x.Parent(), x.Pos(), "need a single receiver in scenario check")
		}
		c.cells[p] = v
	}
	if err := c.checkBody(target); err != nil {
		return err
	}
	if !slices.Contains(c.checkHelpers, target) {
		c.checkHelpers = append(c.checkHelpers, target)
	}
	if results.Len() != 0 {
		c.variable(x)
	}
	return nil
}

func (c *compiler) checkBody(fn *ssa.Function) error {
	if c.checkCost[fn] != 0 {
		return nil
	}
	if c.observers[fn] {
		return at(fn, fn.Pos(), "recursive scenario check")
	}
	c.observers[fn] = true
	if len(fn.Blocks) == 0 {
		return at(fn, fn.Pos(), "missing check body")
	}
	for _, b := range fn.Blocks {
		for _, ins := range b.Instrs {
			switch ins.(type) {
			case *ssa.Store:
				if !c.linked {
					return at(fn, ins.Pos(), "write in scenario check")
				}
				c.misuse(ins, "invariant changed shared state")
			case *ssa.Lookup, *ssa.Extract, *ssa.ChangeType, *ssa.Slice, *ssa.Call, *ssa.FieldAddr, *ssa.IndexAddr, *ssa.DebugRef, *ssa.If, *ssa.Jump, *ssa.Phi, *ssa.Return, *ssa.BinOp, *ssa.UnOp, *ssa.Convert:
			default:
				return at(fn, ins.Pos(), "need a read-only scalar check")
			}
		}
	}
	if err := c.scan(fn); err != nil {
		return err
	}
	cost := 1
	for _, b := range fn.Blocks {
		for _, ins := range c.code(b) {
			cost++
			if x, ok := ins.(*ssa.Call); ok {
				if _, ok := c.direct[x]; ok {
					cost += leafCost(c.callee(x))
				} else {
					cost += c.checkCost[c.callee(x)]
				}
			}
			if cost >= instructionLimit {
				return at(fn, ins.Pos(), "scenario check exceeds instruction limit")
			}
		}
	}
	cost = c.loopCost(fn, cost)
	if cost >= instructionLimit {
		return at(fn, fn.Pos(), "need a bounded scenario check")
	}
	c.checkCost[fn] = cost
	return nil
}

func (c *compiler) emitCheckBody(fn *ssa.Function) {
	for _, v := range c.values {
		if _, param := v.(*ssa.Parameter); v.Parent() == fn && !param {
			c.line("var %s %s", c.vars[v], c.localType(v))
		}
	}
	c.line("goto block%d", c.blocks[fn.Blocks[0]])
	for _, b := range fn.Blocks {
		if len(c.code(b)) == 0 {
			continue
		}
		c.line("block%d:", c.blocks[b])
		for _, ins := range c.code(b) {
			if ret, ok := ins.(*ssa.Return); ok {
				if len(ret.Results) == 0 {
					c.line("return")
				} else {
					c.line("return %s", c.expr(ret.Results[0]))
				}
			} else {
				c.instruction(ins, nil)
			}
		}
	}
	c.line("}")
}

func (c *compiler) emitChecks() {
	for i, fn := range c.checkHelpers {
		params, result := "", ""
		for _, p := range fn.Params {
			if scalar(p.Type()) {
				params += fmt.Sprintf(",%s %s", c.vars[p], c.localType(p))
			}
		}
		if fn.Signature.Results().Len() != 0 {
			result = "bool"
		}
		c.line("func(w *%s) observer%d(id int%s)%s{", c.world, i, params, result)
		c.emitCheckBody(fn)
	}
	for i, item := range c.checks {
		c.line("func(w *%s) check%d()bool{const id=%d", c.world, i, i)
		c.emitCheckBody(item.fn)
	}
	c.line("func(w *%s) Invariant()string{", c.world)
	for i, item := range c.checks {
		if item.kind == invariantCheck {
			c.line("if !w.check%d(){return %q}", i, item.site)
		}
	}
	c.line("return \"\"}")
	c.line("func(w *%s) Predicates(bind func(string,bool,func(*%s)bool)){", c.world, c.world)
	for i, item := range c.checks {
		if item.kind.predicate() {
			c.line("bind(%q,%t,(*%s).check%d)", item.name, item.kind == coverCheck, c.world, i)
		}
	}
	c.line("}")
}

// Checks can be unused or return before a forbidden operation. Report
// misuse only when evaluation reaches it, without mutating the snapshot.
func (c *compiler) misuse(ins ssa.Instruction, reason string) {
	if c.misuses == nil {
		c.misuses = map[ssa.Instruction]string{}
	}
	c.misuses[ins] = codegen.Fragment("@st.PredicateMisuse(%q,%q)", instructionSite(ins), reason)
}

func (c *compiler) emitCheckCall(x *ssa.Call, i int) {
	args := []string{"id"}
	for _, arg := range x.Call.Args {
		if scalar(arg.Type()) {
			args = append(args, c.expr(arg))
		}
	}
	dst := ""
	if c.vars[x] != "" {
		dst = c.vars[x] + "="
	}
	c.line("%sw.observer%d(%s)", dst, i, strings.Join(args, ","))
}
