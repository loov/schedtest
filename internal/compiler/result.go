package compiler

import (
	"go/token"
	"go/types"
	"slices"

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
		if !ok || load.Op != token.MUL || load != v || !registerScalar(v.Type()) {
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
// A boolean recovery only writes a private result. Other deferred
// operations can park on either side of it without observing the write.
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
			list = append(list, c)
		}
	}
	if other != nil && len(list) > 0 && (len(list) != 1 || cells.recovery(list[0]) == nil) {
		fail(fn, other, "mixed helper defers")
	}
	return list
}

// A defer can adjust results and scalar fields of a captured record.
// Keep the evaluated row address, just as for immutable actor and
// channel parameters. A panic discards only private result cells.
type resultDefer struct {
	recovery *helperRecovery
	closure  *ssa.MakeClosure
	cells    results
	loads    map[ssa.Value]ssa.Value
	pauses   []ssa.Instruction
	fields   map[ssa.Value]bool
}

func (p *expansion) bindResultDefer(c *ssa.MakeClosure, cells results, args map[ssa.Value]ssa.Value) *resultDefer {
	fn := c.Fn.(*ssa.Function)
	if len(fn.Blocks) != 1 {
		fail(c.Parent(), c, "need a straight-line result defer")
	}
	d := &resultDefer{closure: c, cells: results{}, loads: map[ssa.Value]ssa.Value{}}
	for i, v := range fn.FreeVars {
		binding := c.Bindings[i]
		if cell := cells[binding]; cell != nil {
			d.cells[v] = cell
			continue
		}
		cell, ok := args[binding].(*captureCell)
		if !ok {
			fail(c.Parent(), c, "need a result or an immutable actor or channel parameter")
		}
		if _, channel := cell.target.Type().(*types.Chan); !channel && !p.actors[cell.target] && p.recordRow(cell.target) == nil && p.records[cell.target] == nil {
			fail(c.Parent(), c, "unsupported result defer capture")
		}
		d.loads[v] = cell.target
	}
	// A panic might be the only reachable exit after registration.
	// Prove the closure even when no RunDefers will visit its body.
	for _, ins := range fn.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Return, *ssa.BinOp, *ssa.Convert:
			continue
		case *ssa.FieldAddr:
			target := d.loads[x.X]
			if target != nil && (p.recordRow(target) != nil || p.records[target] != nil) && registerScalar(x.Type().(*types.Pointer).Elem()) {
				if d.fields == nil {
					d.fields = map[ssa.Value]bool{}
				}
				d.fields[x] = true
				continue
			}
		case *ssa.UnOp:
			if x.Op == token.MUL {
				if d.cells[x.X] != nil || d.fields[x.X] {
					continue
				}
				if target := d.loads[x.X]; target != nil {
					if _, ok := x.X.(*ssa.FreeVar); !ok {
						fail(fn, x, "indirect result defer load")
					}
					d.loads[x] = target
					continue
				}
			}
			if x.Op == token.ARROW && !x.CommaOk && d.loads[x.X] != nil {
				recv := *x
				recv.X = d.loads[x.X]
				d.pauses = append(d.pauses, &recv)
				continue
			}
		case *ssa.Call:
			if len(x.Call.Args) < 2 {
				break
			}
			recv := x.Call.Args[0]
			if !p.actors[d.loads[recv]] || !method(x, recv, "Step") && !method(x, recv, "Choose") {
				break
			}
			for _, arg := range x.Call.Args[1:] {
				if _, ok := arg.(*ssa.Const); !ok {
					fail(fn, x, "need constant deferred pause arguments")
				}
			}
			call := *x
			call.Call.Args = slices.Clone(x.Call.Args)
			call.Call.Args[0] = d.loads[recv]
			d.pauses = append(d.pauses, &call)
			continue
		case *ssa.Store:
			if d.cells[x.Addr] != nil || d.fields[x.Addr] {
				continue
			}
		}
		fail(fn, ins, "unsupported result defer")
	}
	return d
}

// Execute a straight-line result adjustment in the returning block.
// Each load binds its value before any later store, including swaps.
func (p *expansion) runResultDefer(at *ssa.RunDefers, d *resultDefer, args map[ssa.Value]ssa.Value, subst func(ssa.Value) ssa.Value, emit func(ssa.Instruction)) {
	fn := d.closure.Fn.(*ssa.Function)
	body := fn.Blocks[0].Instrs
	p.work += len(body)
	if p.work > maxHelperWork {
		fail(at.Parent(), d.closure, "helper expansion exceeds budget")
	}
	for _, ins := range body {
		switch x := ins.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.Return:
			p.elided[p.block]++
			return
		case *ssa.UnOp:
			if x.Op == token.MUL && !d.fields[x.X] {
				if cell := d.cells[x.X]; cell != nil {
					args[x] = cell.load(at)
				} else {
					args[x] = d.loads[x]
				}
				p.elided[p.block]++
				continue
			}
		case *ssa.Store:
			if d.fields[x.Addr] {
				break
			}
			cell := d.cells[x.Addr]
			cell.block, cell.value = at.Block(), subst(x.Val)
			p.elided[p.block]++
			continue
		}
		emit(ins)
	}
}

// On panic the private result cells are dead. Only constant actor
// pauses and receives can be observed. Give each exit fresh gates.
func (e *emitter) unwindResult(b *body, d *resultDefer, code []ssa.Instruction, budget *int) []ssa.Instruction {
	fn := d.closure.Fn.(*ssa.Function)
	body := fn.Blocks[0].Instrs
	if len(d.fields) > 0 {
		fail(fn, d.closure, "deferred shared field access during panic")
	}
	*budget -= len(body)
	if *budget < 0 {
		fail(d.closure.Parent(), d.closure, "defer expansion exceeds budget")
	}
	for _, ins := range body {
		switch x := ins.(type) {
		case *ssa.BinOp:
			switch x.Op {
			case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT, token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
				if wordType(x.X.Type()) && wordType(x.Y.Type()) {
					continue
				}
			}
			fail(fn, x, "unsupported arithmetic in panicking defer")
		case *ssa.Convert:
			if !wordType(x.X.Type()) || !wordType(x.Type()) {
				fail(fn, x, "unsupported conversion in panicking defer")
			}
		}
	}
	for _, ins := range d.pauses {
		switch x := ins.(type) {
		case *ssa.Call:
			c := *x
			code = append(code, &c)
		case *ssa.UnOp:
			c := *x
			e.channelOp(b, &c, []endpoint{{ch: b.channelAt(x, x.X)}}, false)
			code = append(code, &c)
		}
	}
	return code
}
