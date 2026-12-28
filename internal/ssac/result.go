package ssac

import (
	"go/token"

	"golang.org/x/tools/go/ssa"
)

// Track the last assignment separately in each invocation. Require a
// store in the same original block as each load so neither a branch
// nor a loop can carry an untracked result into the block.
type resultCell struct {
	block *ssa.BasicBlock
	value ssa.Value
}

func (c *resultCell) load(at ssa.Instruction) ssa.Value {
	if c.block != at.Block() {
		fail(at.Parent(), at, "need a local assignment before loading a result")
	}
	return c.value
}

type results map[ssa.Value]*resultCell

// With deferred calls SSA stores results in addressable locals, then
// reloads them after RunDefers. Only the invocation and its
// deferred closures may access these cells.
func resultCells(fn *ssa.Function) results {
	r := fn.Recover
	if r == nil || emptyRecovery(fn) {
		return nil
	}
	n := fn.Signature.Results().Len()
	if len(r.Preds) != 0 || len(r.Instrs) != n+1 {
		fail(fn, nil, "unsupported recovery block")
	}
	ret, ok := r.Instrs[n].(*ssa.Return)
	if !ok || len(ret.Results) != n {
		fail(fn, nil, "unsupported recovery return")
	}
	cells := results{}
	for i, v := range ret.Results {
		load, ok := r.Instrs[i].(*ssa.UnOp)
		if !ok || load.Op != token.MUL || load != v || !scalar(v.Type()) {
			fail(fn, r.Instrs[i], "need a scalar recovery result")
		}
		cell, ok := load.X.(*ssa.Alloc)
		if !ok || cells[cell] != nil {
			fail(fn, load, "need a private result cell")
		}
		for _, use := range *cell.Referrers() {
			switch x := use.(type) {
			case *ssa.DebugRef:
				continue
			case *ssa.MakeClosure:
				d, ok := onlyUser(x).(*ssa.Defer)
				if ok && d.Call.Value == x && d.Block() == fn.Blocks[0] {
					continue
				}
			case *ssa.Store:
				if x.Addr == cell {
					continue
				}
			case *ssa.UnOp:
				if x.Op == token.MUL {
					continue
				}
			}
			fail(fn, use, "escaping helper result")
		}
		cells[cell] = new(resultCell)
	}
	return cells
}

// A list in the entry block has the same order on every return path.
// Keep mutex defers on their own path until both kinds can share a stack.
func (cells results) deferred(fn *ssa.Function) []*ssa.MakeClosure {
	if len(cells) == 0 {
		return nil
	}
	var list []*ssa.MakeClosure
	var other *ssa.Defer
	for _, b := range fn.Blocks {
		for _, ins := range b.Instrs {
			d, ok := ins.(*ssa.Defer)
			if !ok {
				continue
			}
			c, ok := d.Call.Value.(*ssa.MakeClosure)
			if !ok {
				other = d
				continue
			}
			if b != fn.Blocks[0] || onlyUser(c) != d || len(d.Call.Args) != 0 {
				fail(fn, d, "need a direct entry defer")
			}
			for _, v := range c.Bindings {
				if cells[v] == nil {
					fail(fn, d, "defer must capture only results")
				}
			}
			list = append(list, c)
		}
	}
	if other != nil && len(list) > 0 {
		fail(fn, other, "mixed helper defers")
	}
	return list
}

// Execute a straight-line result adjustment in the returning block.
// Each load binds its value before any later store, including swaps.
func (p *expansion) runResultDefer(at *ssa.RunDefers, c *ssa.MakeClosure, cells results, args map[ssa.Value]ssa.Value, subst func(ssa.Value) ssa.Value, emit func(ssa.Instruction)) {
	fn := c.Fn.(*ssa.Function)
	if len(fn.Blocks) != 1 {
		fail(at.Parent(), c, "need a straight-line result defer")
	}
	captured := results{}
	for i, v := range fn.FreeVars {
		captured[v] = cells[c.Bindings[i]]
	}
	body := fn.Blocks[0].Instrs
	p.work += len(body)
	if p.work > maxHelperWork {
		fail(at.Parent(), c, "helper expansion exceeds budget")
	}
	for _, ins := range body {
		switch x := ins.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.Return:
			p.elided[p.block]++
			return
		case *ssa.UnOp:
			if x.Op == token.MUL && captured[x.X] != nil {
				args[x] = captured[x.X].load(at)
				p.elided[p.block]++
				continue
			}
		case *ssa.Store:
			if cell := captured[x.Addr]; cell != nil {
				cell.block, cell.value = at.Block(), subst(x.Val)
				p.elided[p.block]++
				continue
			}
		case *ssa.BinOp, *ssa.Convert:
			emit(ins)
			continue
		}
		fail(fn, ins, "unsupported result defer")
	}
}
