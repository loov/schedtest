package compiler

import (
	"go/token"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// A deferred literal with a straight-line, non-faulting body can run
// inside release. Each registration saves its own captured offsets.
// A paused cleanup also needs temporaries distinct from the pending
// return values in its caller.
func (c *compiler) cleanupBody(d *ssa.Defer, lit *ssa.MakeClosure) error {
	fn := lit.Fn.(*ssa.Function)
	if len(fn.Blocks) != 1 || len(fn.Params) != 0 || fn.Signature.Results().Len() != 0 || !onlyDefer(lit, d) {
		return at(d.Parent(), d.Pos(), "need a single deferred literal")
	}
	for _, ins := range fn.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.FieldAddr, *ssa.Return, *ssa.Store, *ssa.ChangeType, *ssa.Convert:
			continue
		case *ssa.Call:
			target := x.Call.StaticCallee()
			if _, controlled := c.controls[x]; controlled || target == nil || c.callee(x) != target {
				break
			}
			if target.Object() == c.step || target.Object() == c.index {
				continue
			}
			if target.Object() == c.choose && nonnegative(x.Call.Args[2], 0) > 0 {
				c.cleanupChoice = true
				continue
			}
		case *ssa.UnOp:
			if x.Op == token.ARROW {
				c.cleanupChoice = true
			}
			continue
		case *ssa.BinOp:
			if plainBinary(x) {
				continue
			}
		}
		return at(fn, ins.Pos(), "need a non-faulting deferred operation")
	}
	c.cleanups = append(c.cleanups, fn)
	n := len(c.offers)
	if err := c.scan(fn); err != nil {
		return err
	}
	c.suspends = c.suspends || len(c.offers) != n
	return nil
}

func onlyDefer(lit *ssa.MakeClosure, d *ssa.Defer) bool {
	for _, user := range *lit.Referrers() {
		if _, ok := user.(*ssa.DebugRef); !ok && user != d {
			return false
		}
	}
	return true
}

func (c *compiler) cleanup(fn *ssa.Function) bool { return slices.Contains(c.cleanups, fn) }

func (c *compiler) capturedOffsets(d *ssa.Defer) []ssa.Value {
	lit, ok := d.Call.Value.(*ssa.MakeClosure)
	if !ok {
		return nil
	}
	var result []ssa.Value
	for _, src := range lit.Bindings {
		v := c.cells[src]
		if v.target != nil && v.target.indexValue != nil && !slices.Contains(result, v.target.indexValue) {
			result = append(result, v.target.indexValue)
		}
	}
	return result
}

func (c *compiler) emitCleanup(i int, d *ssa.Defer, after map[ssa.Instruction][]spill) {
	fn := d.Call.StaticCallee()
	offsets := c.capturedOffsets(d)
	for _, v := range offsets {
		c.line("%s:=s.capture%d_%s[level]", c.vars[v], i, c.vars[v])
		c.line("_=%s", c.vars[v])
	}
	for _, v := range c.values {
		if v.Parent() == fn {
			c.line("var %s %s", c.vars[v], c.localType(v))
		}
	}
	if c.stackedLocals {
		c.line("depth:=level;_=depth")
	}
	code := c.code(fn.Blocks[0])
	c.line("switch s.pc{")
	for _, ins := range code {
		if c.gates[ins] {
			c.line("case %d:goto resume%d", c.pc[ins], c.pc[ins])
		}
	}
	c.line("}")
	for _, ins := range code {
		if _, ok := ins.(*ssa.Return); ok {
			continue
		}
		if c.gates[ins] {
			if op := c.comm[ins]; op != nil {
				c.park(op)
			}
			c.save(after[ins])
			c.line("s.pc=%d;s.exit=exit;return false;resume%d:s.pc=0", c.pc[ins], c.pc[ins])
			c.restore(after[ins])
			if len(c.gaps) > 0 {
				c.line("*acted=true")
			}
		}
		c.execute(ins, after)
	}
	for _, v := range offsets {
		c.line("s.capture%d_%s[level]=0", i, c.vars[v])
	}
}
