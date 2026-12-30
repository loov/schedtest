package typed

import (
	"go/token"
	"go/types"
	"slices"

	codegen "github.com/loov/schedtest/internal/compiler"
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
	fold := codegen.LaneRangeIndex(fn, c.code)
	for _, b := range fn.Blocks {
		for _, ins := range c.code(b) {
			if c.moved[ins] != nil {
				return false
			}
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.If, *ssa.Jump, *ssa.Phi, *ssa.Return, *ssa.Panic, *ssa.MakeInterface, *ssa.BinOp:
			case *ssa.Call:
				// Only complete sums can reach a scheduling point. A
				// partially read column would distinguish the workers.
				if target := x.Call.StaticCallee(); target != nil && target.Object() == c.choose {
					continue
				}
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
				if !slices.Contains(c.lanes.columns, c.cells[x.X]) || x != fold && !c.columnSum(x) {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

// A sum is invariant under worker permutations if it reads each row
// exactly once. Follow single-use additions up to the complete sum.
// All the loads must come from the same column without a pause between
// them, including when the actor reloads a captured slice header.
func (c *compiler) columnSum(addr *ssa.IndexAddr) bool {
	if !wordScalar(addr.Type().Underlying().(*types.Pointer).Elem()) {
		return false
	}
	load, ok := singleUser(addr).(*ssa.UnOp)
	if !ok || load.Op != token.MUL {
		return false
	}
	column := c.cells[addr.X]
	block := addr.Block()
	seen := make(map[int]bool)
	var collect func(ssa.Value) bool
	collect = func(v ssa.Value) bool {
		switch x := v.(type) {
		case *ssa.BinOp:
			return x.Op == token.ADD && x.Block() == block && collect(x.X) && collect(x.Y) && singleUser(x.X) == x && singleUser(x.Y) == x
		case *ssa.UnOp:
			a, ok := x.X.(*ssa.IndexAddr)
			if !ok || a.Block() != block || x.Block() != block || x.Op != token.MUL || c.cells[a.X] != column || singleUser(a) != x {
				return false
			}
			i := nonnegative(a.Index, -1)
			if i < 0 || i >= c.lanes.count || seen[i] {
				return false
			}
			seen[i] = true
			return true
		}
		return false
	}
	var v ssa.Value = load
	for {
		add, ok := singleUser(v).(*ssa.BinOp)
		if !ok || add.Op != token.ADD || add.Block() != block {
			return false
		}
		clear(seen)
		if !collect(add) {
			return false
		}
		if len(seen) == c.lanes.count {
			// For each address, check its own interval up to the sum.
			started := false
			for _, ins := range c.code(block) {
				if ins == add {
					return started
				}
				if ins == addr {
					started = true
				}
				if started {
					switch x := ins.(type) {
					case *ssa.DebugRef, *ssa.IndexAddr:
					case *ssa.UnOp:
						if x.Op != token.MUL {
							return false
						}
					case *ssa.BinOp:
						if x.Op != token.ADD {
							return false
						}
					default:
						return false
					}
				}
			}
			return false
		}
		v = add
	}
}
