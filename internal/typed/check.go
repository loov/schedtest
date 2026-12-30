package typed

import (
	"fmt"
	"path/filepath"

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

func (c *compiler) checkBody(fn *ssa.Function) error {
	if c.observers[fn] {
		return nil
	}
	c.observers[fn] = true
	visited := map[*ssa.BasicBlock]bool{}
	var validate func(*ssa.BasicBlock) error
	validate = func(b *ssa.BasicBlock) error {
		if done, seen := visited[b]; seen {
			if !done {
				return at(fn, b.Instrs[0].Pos(), "loop in scenario check")
			}
			return nil
		}
		visited[b] = false
		for _, ins := range c.code(b) {
			switch ins.(type) {
			case *ssa.ChangeType, *ssa.Slice, *ssa.Call, *ssa.FieldAddr, *ssa.IndexAddr, *ssa.DebugRef, *ssa.If, *ssa.Jump, *ssa.Phi, *ssa.Return, *ssa.BinOp, *ssa.UnOp, *ssa.Convert:
			default:
				return at(fn, ins.Pos(), "need a read-only scalar check")
			}
		}
		for _, next := range b.Succs {
			if err := validate(next); err != nil {
				return err
			}
		}
		visited[b] = true
		return nil
	}
	if len(fn.Blocks) == 0 {
		return at(fn, fn.Pos(), "missing check body")
	}
	if err := validate(fn.Blocks[0]); err != nil {
		return err
	}
	return c.scan(fn)
}

func (c *compiler) emitChecks() {
	for i, item := range c.checks {
		c.line("func(w *%s) check%d()bool{const id=%d", c.world, i, i)
		for _, v := range c.values {
			if v.Parent() == item.fn {
				c.line("var %s %s", c.vars[v], localType(v))
			}
		}
		c.line("goto block%d", c.blocks[item.fn.Blocks[0]])
		for _, b := range item.fn.Blocks {
			c.line("block%d:", c.blocks[b])
			for _, ins := range c.code(b) {
				if ret, ok := ins.(*ssa.Return); ok {
					c.line("return %s", c.expr(ret.Results[0]))
				} else {
					c.instruction(ins, nil)
				}
			}
		}
		c.line("}")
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
