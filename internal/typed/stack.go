package typed

import (
	"fmt"
	"go/constant"
	"go/types"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// Stack storage depends on simultaneous calls, not the number of call
// sites. Unknown cycles retain the requested bound and the runtime test.
func (c *compiler) stackDepth() int {
	type edge struct {
		call   *ssa.Call
		target *ssa.Function
	}
	edges := map[*ssa.Function][]edge{}
	self := map[*ssa.Function][]*ssa.Call{}
	for target, calls := range c.calls {
		for _, x := range calls {
			if x.Parent() == target {
				self[target] = append(self[target], x)
			} else {
				edges[x.Parent()] = append(edges[x.Parent()], edge{x, target})
			}
		}
	}
	seen := map[*ssa.Function]int{}
	var visit func(*ssa.Function) int
	visit = func(fn *ssa.Function) int {
		if d, ok := seen[fn]; ok {
			return d
		}
		seen[fn] = c.depth
		depth := 0
		for _, edge := range edges[fn] {
			x, target := edge.call, edge.target
			children := visit(target)
			if children >= c.depth {
				return c.depth
			}
			extra := 0
			if calls := self[target]; len(calls) > 0 {
				index, _, bad := fixed.Countdown(target, calls)
				if bad != nil {
					return c.depth
				}
				arg := c.arguments(x)[index]
				switch v := arg.(type) {
				case *ssa.Const:
					n, ok := constant.Int64Val(normalized(v).Value)
					if !ok || n < 0 || n >= int64(c.depth-children) {
						return c.depth
					}
					extra = int(n)
				case *ssa.Call:
					if !c.isChoice(v) || c.dynamic[v] != nil {
						return c.depth
					}
					n, _ := constant.Int64Val(normalized(v.Call.Args[2].(*ssa.Const)).Value)
					if n > int64(c.depth-children) {
						return c.depth
					}
					extra = int(n) - 1
				default:
					return c.depth
				}
			}
			depth = max(depth, 1+children+extra)
		}
		seen[fn] = depth
		return depth
	}
	depth := 0
	for actor := range c.actors {
		depth = max(depth, visit(actor))
	}
	return depth
}

// A single constant root lets us reconstruct a countdown from the
// current depth. Otherwise the stack bound also bounds the counter,
// so a choice of depth need not cost an int in every pending call.
func (c *compiler) countdowns() map[ssa.Value]string {
	derived := map[ssa.Value]string{}
	if c.depth == c.limit {
		return derived
	}
	for fn, calls := range c.calls {
		var self, roots []*ssa.Call
		for _, x := range calls {
			if x.Parent() == fn {
				self = append(self, x)
			} else {
				roots = append(roots, x)
			}
		}
		if len(self) == 0 {
			continue
		}
		i, _, bad := fixed.Countdown(fn, self)
		if bad != nil {
			continue
		}
		param := fn.Params[i]
		derived[param] = ""
		if len(roots) == 1 && c.actors[roots[0].Parent()] {
			if arg, ok := c.arguments(roots[0])[i].(*ssa.Const); ok {
				derived[param] = fmt.Sprintf("%s-(int(depth)-1)", c.expr(arg))
			}
		}
	}
	return derived
}

type spill struct {
	save, restore string
}

// Calls sharing a stack level can use the same storage. A scheduler
// pause only ever occupies the top level, and the actor only the bottom.
// Clear each slot when reading it back to keep snapshots canonical.
func (c *compiler) layout(after map[ssa.Instruction]liveSet) (map[ssa.Instruction][]spill, fields) {
	derived := c.countdowns()
	fields := fields{}
	saved := map[ssa.Instruction][]spill{}
	for call, live := range after {
		group, index, size := "frame", "[depth-1]", max(1, c.depth-1)
		if c.cleanup(call.Parent()) {
			group, index, size = "cleanup", "", 0
		} else if c.pauseSlot(call) {
			group, index, size = "pause", "", 0
		} else if c.actors[call.Parent()] {
			group, index, size = "root", "", 0
		} else if c.levels != nil {
			index = fmt.Sprintf("[%d]", c.levels[call.Parent()]-1)
		}
		// Once.Do can park at the stack limit and return without
		// invoking a callback. Its final gate still needs a spill.
		if len(c.once.calls) > 0 && c.depth == c.limit && size > 0 {
			size = c.depth
		}
		// Once the last local alias dies, stale copies of the old
		// contents must not distinguish otherwise identical states.
		if len(c.views.growth) > 0 {
			for _, v := range c.values {
				x, ok := v.(*ssa.Call)
				if !ok || x.Parent() != call.Parent() {
					continue
				}
				if a := c.views.growth[x]; a != nil && a.local && !liveView(x, live) {
					saved[call] = append(saved[call], spill{save: "clear(" + a.reference() + "[:])"})
				}
			}
		}
		counts := map[types.BasicKind]int{}
		for _, v := range c.values {
			if !live[v] {
				continue
			}
			local := c.vars[v]
			expr, counter := derived[v]
			if expr != "" {
				saved[call] = append(saved[call], spill{restore: local + "=" + expr})
				continue
			}
			t := c.localType(v)
			if counter {
				t = word(c.depth)
			}
			slot := group + "Row" + local
			if basic, ok := t.Underlying().(*types.Basic); ok {
				typ := basic.Kind()
				slot = fmt.Sprintf("%s%d_%d", group, typ, counts[typ])
				counts[typ]++
			}
			fields[slot] = t
			if size != 0 {
				fields[slot] = types.NewArray(fields[slot], int64(size))
			}
			field := "s." + slot + index
			c.saveBacking(call, v, field)
			if k := c.nodes.values[v]; k != nil {
				c.nodes.saved[call] = append(c.nodes.saved[call], fmt.Sprintf("move(%d,&%s)", k.id, field))
			}
			store, load := local, field
			if counter {
				store = t.String() + "(" + store + ")"
				load = "int(" + load + ")"
			}
			saved[call] = append(saved[call], spill{
				save:    field + "=" + store,
				restore: local + "=" + load + ";" + field + "=" + zeroValue(t),
			})
		}
	}
	return saved, fields
}

func word(n int) types.Type {
	switch {
	case n < 256:
		return types.Typ[types.Uint8]
	case n < 65536:
		return types.Typ[types.Uint16]
	default:
		return types.Typ[types.Int]
	}
}

// When each reachable helper has one incoming edge, its return
// address and stack level are constants. Discovery visits each caller
// before its children. A cycle would need a second incoming edge.
func (c *compiler) staticStack() map[*ssa.Function]int {
	if c.depth == c.limit || c.stackedLocals {
		return nil
	}
	levels := map[*ssa.Function]int{}
	for _, fn := range c.functions {
		if c.actors[fn] {
			continue
		}
		incoming := c.calls[fn]
		if len(incoming) != 1 {
			return nil
		}
		levels[fn] = levels[incoming[0].Parent()] + 1
	}
	return levels
}
