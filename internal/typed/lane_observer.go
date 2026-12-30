package typed

import (
	"go/token"
	"go/types"
	"slices"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// An outside reader must finish each reduction without pausing. A
// partial sum or a saved element address would pin the workers.
func (c *compiler) rowObserver(e entry, positions map[*cell]bool) bool {
	if c.memory || c.metered || len(c.ops) > 0 || len(c.operandChecks) > 0 {
		return false
	}
	for _, v := range e.captures {
		if v.target != nil && (v.target.body.fn != nil || slices.Contains(c.lanes.columns, v.target)) {
			continue
		}
		if positions[v] || v.indexed || !slices.Contains(c.shared, v) || !(scalar(v.typ) || c.isLocker(v)) {
			return false
		}
	}
	return c.observesRows(e.fn)
}

func (c *compiler) observesRows(fn *ssa.Function) bool {
	fold := fixed.LaneRangeIndex(fn, c.code)
	for _, b := range fn.Blocks {
		for _, ins := range c.code(b) {
			if c.moved[ins] != nil {
				return false
			}
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.If, *ssa.Jump, *ssa.Phi, *ssa.Return, *ssa.Panic, *ssa.MakeInterface, *ssa.BinOp:
			case *ssa.Call:
				if use := c.mutex.uses[x]; use.cell != nil {
					if !slices.Contains(c.shared, use.cell) || use.op != c.mutex.lock && use.op != c.mutex.unlock {
						return false
					}
					continue
				}
				if _, ok := c.size(x); ok || extremum(x) != "" {
					continue
				}
				child := c.callee(x)
				if child == nil || len(child.FreeVars) != 0 || len(c.dispatch[x]) != 0 || len(c.calls[child]) != 1 || c.calls[child][0] != x || !c.observesRows(child) {
					return false
				}
			case *ssa.Store:
				if _, ok := x.Addr.(*ssa.Global); !ok || !scalar(x.Val.Type()) {
					return false
				}
			case *ssa.UnOp:
				if x.Op != token.MUL {
					return false
				}
				switch x.X.(type) {
				case *ssa.FreeVar, *ssa.Global, *ssa.IndexAddr:
				default:
					return false
				}
			case *ssa.IndexAddr:
				if !slices.Contains(c.lanes.columns, c.cells[x.X]) || x != fold && !c.bothRows(x) {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

// Both loads in a two-row sum have exactly one user. Only constant
// indices and scalar operations may occur between them.
func (c *compiler) bothRows(addr *ssa.IndexAddr) bool {
	if c.lanes.count != 2 || !wordScalar(addr.Type().Underlying().(*types.Pointer).Elem()) {
		return false
	}
	load, ok := singleUser(addr).(*ssa.UnOp)
	if !ok || load.Op != token.MUL {
		return false
	}
	add, ok := singleUser(load).(*ssa.BinOp)
	if !ok || add.Op != token.ADD || add.Block() != addr.Block() || load.Block() != addr.Block() {
		return false
	}
	other := add.X
	if other == load {
		other = add.Y
	}
	read, ok := other.(*ssa.UnOp)
	if !ok || read.Op != token.MUL || read.Block() != add.Block() {
		return false
	}
	peer, ok := read.X.(*ssa.IndexAddr)
	if !ok || peer.X != addr.X || peer.Block() != add.Block() {
		return false
	}
	i, j := nonnegative(addr.Index, -1), nonnegative(peer.Index, -1)
	if i < 0 || j < 0 || i > 1 || j != 1-i {
		return false
	}
	started := false
	for _, ins := range c.code(add.Block()) {
		if ins == add {
			return started
		}
		if ins == load || ins == read {
			started = true
		}
		if _, debug := ins.(*ssa.DebugRef); started && !debug && ins != addr && ins != peer && ins != load && ins != read {
			return false
		}
	}
	return false
}
