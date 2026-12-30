package typed

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// Reserve space for every append, counting both sides of branches.
// Each site must execute at most once per actor. Reallocation would
// change the identity of earlier views, so leave it out of this proof.
func (c *compiler) planAppends() error {
	c.appends = map[*ssa.Call][]*ssa.Store{}
	remaining := map[*cell]int{}
	counts := map[*ssa.Function]int{}
	for _, e := range c.entries {
		counts[e.fn]++
	}
	for _, fn := range c.functions {
		for _, b := range fn.Blocks {
			for _, ins := range b.Instrs {
				x, ok := ins.(*ssa.Call)
				if !ok {
					continue
				}
				op, ok := x.Call.Value.(*ssa.Builtin)
				if !ok || op.Object() != types.Universe.Lookup("append") {
					continue
				}
				args := x.Call.Args
				if len(args) != 2 || !singleVisit(b) {
					return at(fn, x.Pos(), "need a bounded append")
				}
				load, ok := args[0].(*ssa.UnOp)
				if !ok || load.Op != token.MUL || c.cells[load.X] == nil {
					return at(fn, x.Pos(), "need a captured slice")
				}
				header := c.cells[load.X]
				array := header.target
				if array == nil || !array.array || len(array.backing.columns) > 0 {
					return at(fn, x.Pos(), "need a fixed append backing")
				}
				for _, user := range *x.Referrers() {
					switch u := user.(type) {
					case *ssa.DebugRef:
						continue
					case *ssa.Store:
						if c.cells[u.Addr] == header {
							continue
						}
					}
					return at(fn, x.Pos(), "need the appended header stored back to the same slice")
				}
				view, stores := fixed.LiteralArgs(args[1], x)
				if len(stores) == 0 {
					return at(fn, x.Pos(), "need individual append operands")
				}
				if array.length == nil {
					n := len(array.members)
					length := &cell{field: fmt.Sprintf("X%d", len(c.shared)), label: header.label + ".len", typ: types.Typ[types.Int], initial: ssa.NewConst(constant.MakeInt64(int64(n)), types.Typ[types.Int])}
					c.shared = append(c.shared, length)
					// Other headers can point at the same backing with a different length.
					copy := *array
					copy.length = length
					header.target = &copy
					remaining[header] = cap(array.members) - n
				}
				remaining[header] -= counts[fn] * len(stores)
				if remaining[header] < 0 {
					return at(fn, x.Pos(), "append may exceed capacity")
				}
				c.appends[x] = stores
				fixed.OmitLiteral(view, stores, c.omit)
				if view.X.(*ssa.Alloc).Heap {
					for _, s := range stores {
						c.access(s, "write")
					}
				}
			}
		}
	}
	return nil
}

func singleVisit(b *ssa.BasicBlock) bool {
	seen := map[*ssa.BasicBlock]bool{}
	var returns func(*ssa.BasicBlock) bool
	returns = func(block *ssa.BasicBlock) bool {
		if seen[block] {
			return false
		}
		seen[block] = true
		for _, next := range block.Succs {
			if next == b || returns(next) {
				return true
			}
		}
		return false
	}
	return !returns(b)
}

func lengthOf(x *ssa.Call) bool {
	op, ok := x.Call.Value.(*ssa.Builtin)
	return ok && op.Object() == types.Universe.Lookup("len")
}

// An observer cannot suspend or mutate the header. A dominating
// length check therefore protects a later load from that same slice.
func (c *compiler) guardedIndex(x *ssa.IndexAddr, base *cell, i int) bool {
	if !c.observers[x.Parent()] || base.length == nil || i < 0 || i >= cap(base.members) {
		return false
	}
	for b := x.Block().Idom(); b != nil; b = b.Idom() {
		branch, ok := b.Instrs[len(b.Instrs)-1].(*ssa.If)
		if !ok || len(b.Succs[0].Preds) != 1 || !b.Succs[0].Dominates(x.Block()) {
			continue
		}
		cmp, ok := branch.Cond.(*ssa.BinOp)
		if !ok {
			continue
		}
		call, ok := cmp.X.(*ssa.Call)
		if !ok || !lengthOf(call) || c.cells[call.Call.Args[0]] != base {
			continue
		}
		n := nonnegative(cmp.Y, -1)
		if (cmp.Op == token.EQL || cmp.Op == token.GEQ) && n > i || cmp.Op == token.GTR && n >= i {
			return true
		}
	}
	return false
}

func (c *compiler) emitAppend(x *ssa.Call, stores []*ssa.Store) {
	src := x.Call.Args[0]
	base := c.cells[src]
	n := c.expr(src)
	for i, store := range stores {
		c.line("w.Shared.%s[%s+%d]=%s", base.field, n, base.offset+i, c.expr(store.Val))
	}
	c.line("%s=%s+%d", c.vars[x], n, len(stores))
	if len(c.gaps) > 0 && c.memory {
		c.line("acted=true")
	}
}
