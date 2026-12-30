package typed

import (
	"go/types"
	"slices"
	"strconv"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// In an acyclic function each defer runs at most once per invocation.
// A topological numbering lets a bit set encode both membership and
// order, including conditional registrations which join before return.
func (c *compiler) planDefers(fn *ssa.Function) error {
	if fn.Recover == nil {
		return nil
	}
	visited := map[*ssa.BasicBlock]bool{}
	var visit func(*ssa.BasicBlock) error
	visit = func(b *ssa.BasicBlock) error {
		if done, seen := visited[b]; seen {
			if !done {
				return at(fn, b.Instrs[0].Pos(), "loop in function with deferred calls")
			}
			return nil
		}
		visited[b] = false
		for _, next := range b.Succs {
			if err := visit(next); err != nil {
				return err
			}
		}
		for _, ins := range slices.Backward(c.code(b)) {
			d, ok := ins.(*ssa.Defer)
			if !ok {
				continue
			}
			if d.DeferStack != nil {
				return at(fn, d.Pos(), "need an ordinary defer stack")
			}
			if op, v := c.groupOperation(d); v == nil || op != c.group.done {
				callee := d.Call.StaticCallee()
				if callee == nil || c.mutex.unlock == nil || callee.Object() != c.mutex.unlock || len(d.Call.Args) != 1 {
					return at(fn, d.Pos(), "need a direct deferred release")
				}
				cell := c.cells[d.Call.Args[0]]
				if cell == nil || !types.Identical(cell.typ, c.mutex.typ) {
					return at(fn, d.Pos(), "need a fixed deferred mutex")
				}
			}
			if len(c.deferred) == 64 {
				return at(fn, d.Pos(), "too many deferred releases")
			}
			c.deferred = append(c.deferred, d)
		}
		visited[b] = true
		return nil
	}
	return visit(fn.Blocks[0])
}

func (c *compiler) emitDefers() {
	if len(c.deferred) == 0 {
		return
	}
	extra := ""
	if len(c.gaps) > 0 {
		extra = ",acted *bool"
	}
	c.line("func(w *%s) release(s *%s,level int%s)bool{", c.world, c.name, extra)
	c.line("pending:=s.pending[level];s.pending[level]=0")
	for i, d := range c.deferred {
		field := c.cells[d.Call.Args[0]].field
		c.line("if pending&(1<<%d)!=0{", i)
		if op, v := c.groupOperation(d); v != nil && op == c.group.done {
			c.line("w.Shared.%s--; if w.Shared.%s<0{", field, field)
			c.recordFault(groupPanic(d))
			c.line("return false}")
			if len(c.gaps) > 0 {
				c.line("if w.Shared.%s==0{*acted=true}", field)
			}
			c.line("}")
			continue
		}
		if len(c.gaps) > 0 {
			c.line("*acted=true")
		}
		c.line("if !w.Shared.%s{", field)
		c.recordFault(fault{text: fixed.AssertionPrefix(d.Parent(), d.Pos()) + "sync: unlock of unlocked mutex"})
		c.line("return false}")
		c.line("w.Shared.%s=false}", field)
	}
	c.line("return true}")
}

func (c *compiler) pending() {
	if n := len(c.deferred); n > 0 {
		width := 8
		// The pending bits and the static continuation occupy at least
		// one word together. Widen short arrays to avoid hash padding.
		for width < n || (c.levels != nil && width*(c.depth+1) < 32) {
			width *= 2
		}
		c.line("pending [%d]uint%d", c.depth+1, width)
	}
}

func (c *compiler) level(fn *ssa.Function) string {
	if c.levels != nil {
		return strconv.Itoa(c.levels[fn])
	}
	return "int(s.depth)"
}

func (c *compiler) passActed() string {
	if len(c.gaps) > 0 {
		return ",&acted"
	}
	return ""
}
