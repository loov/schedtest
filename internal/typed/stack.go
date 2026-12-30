package typed

import (
	"fmt"
	"go/constant"
	"go/types"
	"maps"
	"slices"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// Stack storage depends on simultaneous calls, not the number of call
// sites. Unknown cycles retain the requested bound and the runtime test.
func (c *compiler) stackDepth() int {
	edges := map[*ssa.Function][]*ssa.Call{}
	self := map[*ssa.Function][]*ssa.Call{}
	for target, calls := range c.calls {
		for _, x := range calls {
			if x.Parent() == target {
				self[target] = append(self[target], x)
			} else {
				edges[x.Parent()] = append(edges[x.Parent()], x)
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
		for _, x := range edges[fn] {
			target := x.Call.StaticCallee()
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
				arg := x.Call.Args[index]
				switch v := arg.(type) {
				case *ssa.Const:
					n, ok := constant.Int64Val(v.Value)
					if !ok || n < 0 || n >= int64(c.depth-children) {
						return c.depth
					}
					extra = int(n)
				case *ssa.Call:
					if !c.isChoice(v) {
						return c.depth
					}
					n, _ := constant.Int64Val(v.Call.Args[2].(*ssa.Const).Value)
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
	return visit(c.functions[0])
}

type spill struct {
	local, slot, zero string
}

// Calls sharing a stack level can use the same storage. A scheduler
// pause only ever occupies the top level, and the actor only the bottom.
// Clear each slot when reading it back to keep snapshots canonical.
func (c *compiler) layout(after map[*ssa.Call]liveSet) map[*ssa.Call][]spill {
	fields := map[string]string{}
	saved := map[*ssa.Call][]spill{}
	for call, live := range after {
		target := call.Call.StaticCallee()
		if _, fails := c.failures[call]; fails {
			continue
		}
		group, index, size := "frame", "[s.depth-1]", fmt.Sprintf("[%d]", max(1, c.depth-1))
		if target.Object() == c.step || target.Object() == c.choose {
			group, index, size = "pause", "", ""
		} else if call.Parent() == c.functions[0] {
			group, index, size = "root", "", ""
		}
		counts := map[types.BasicKind]int{}
		for _, v := range c.values {
			if !live[v] {
				continue
			}
			typ := v.Type().Underlying().(*types.Basic).Kind()
			slot := fmt.Sprintf("%s%d_%d", group, typ, counts[typ])
			counts[typ]++
			fields[slot] = size + types.Typ[typ].Name()
			zero := "0"
			if typ == types.Bool {
				zero = "false"
			}
			saved[call] = append(saved[call], spill{c.vars[v], "s." + slot + index, zero})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		c.line("%s %s", name, fields[name])
	}
	return saved
}

func word(n int) string {
	switch {
	case n < 256:
		return "uint8"
	case n < 65536:
		return "uint16"
	default:
		return "int"
	}
}
