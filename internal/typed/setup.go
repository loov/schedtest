package typed

import (
	"fmt"
	"go/constant"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

type entry struct {
	fn    *ssa.Function
	label string
}

func (c *compiler) setup(setup *ssa.Function, start, group types.Object) error {
	if len(setup.Blocks) != 1 || len(setup.Params) != 1 || setup.Signature.Results().Len() != 0 || len(setup.FreeVars) != 0 || setup.TypeParams().Len() != 0 {
		return at(setup, setup.Pos(), "need a straight-line scenario setup")
	}
	for _, ins := range setup.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Return:
			continue
		case *ssa.Call:
			target := x.Call.StaticCallee()
			args := x.Call.Args
			if target == nil || len(args) == 0 || args[0] != setup.Params[0] || (target.Object() != start && target.Object() != group) {
				break
			}
			label, ok := literal(args[1])
			fn, direct := args[len(args)-1].(*ssa.Function)
			if !ok || !direct || fn.Pkg != setup.Pkg || len(fn.FreeVars) != 0 {
				return at(setup, x.Pos(), "need a constant name and a closed actor")
			}
			if !c.actors[fn] {
				c.actors[fn] = true
				c.functions = append(c.functions, fn)
			}
			if target.Object() == start {
				if label == "" {
					label = fmt.Sprintf("actor%d", len(c.entries))
				}
				c.entries = append(c.entries, entry{fn, label})
			} else {
				n, ok := args[2].(*ssa.Const)
				if !ok {
					return at(setup, x.Pos(), "need a constant group size")
				}
				size, ok := constant.Int64Val(n.Value)
				if !ok || size < 1 || size > 1024 {
					return at(setup, x.Pos(), "need 1..1024 actors per group")
				}
				for i := range size {
					c.entries = append(c.entries, entry{fn, fmt.Sprintf("%s[%d]", label, i)})
				}
			}
			continue
		}
		return at(setup, ins.Pos(), fmt.Sprintf("unsupported setup instruction %T", ins))
	}
	if len(c.entries) == 0 {
		return at(setup, setup.Pos(), "missing actor")
	}
	return nil
}
