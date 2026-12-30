package typed

import (
	"fmt"
	"go/constant"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

type entry struct {
	call  *ssa.Call
	fn    *ssa.Function
	label string
}

type cell struct {
	label   string
	field   string
	typ     types.Type
	initial *ssa.Const
}

func (c *compiler) setup(setup *ssa.Function, start, group, invariant, predicate, cover types.Object) error {
	c.cells = map[ssa.Value]*cell{}
	c.observers = map[*ssa.Function]bool{}
	if len(setup.Blocks) != 1 || len(setup.Params) != 1 || setup.Signature.Results().Len() != 0 || len(setup.FreeVars) != 0 || setup.TypeParams().Len() != 0 {
		return at(setup, setup.Pos(), "need a straight-line scenario setup")
	}
	for _, ins := range setup.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Return:
			continue
		case *ssa.Alloc:
			typ := x.Type().(*types.Pointer).Elem()
			if !scalar(typ) && (c.mutex.typ == nil || !types.Identical(typ, c.mutex.typ)) {
				break
			}
			v := &cell{label: x.Comment, field: fmt.Sprintf("X%d", len(c.shared)), typ: typ}
			c.shared = append(c.shared, v)
			c.cells[x] = v
			continue
		case *ssa.Store:
			v := c.cells[x.Addr]
			init, ok := x.Val.(*ssa.Const)
			if v == nil || !ok || !scalar(init.Type()) {
				break
			}
			v.initial = init
			continue
		case *ssa.MakeClosure:
			fn, ok := x.Fn.(*ssa.Function)
			if !ok || fn.Pkg != setup.Pkg {
				break
			}
			for i, src := range x.Bindings {
				dst := fn.FreeVars[i]
				if c.cells[src] == nil || (c.cells[dst] != nil && c.cells[dst] != c.cells[src]) {
					return at(setup, x.Pos(), "need a stable captured cell")
				}
				c.cells[dst] = c.cells[src]
			}
			continue
		case *ssa.Call:
			target := x.Call.StaticCallee()
			args := x.Call.Args
			if target == nil || len(args) < 2 || args[0] != setup.Params[0] {
				break
			}
			fn, _ := args[len(args)-1].(*ssa.Function)
			if closure, ok := args[len(args)-1].(*ssa.MakeClosure); ok {
				fn, _ = closure.Fn.(*ssa.Function)
			}
			if fn == nil || fn.Pkg != setup.Pkg {
				break
			}
			switch target.Object() {
			case invariant, predicate, cover:
				if err := c.addCheck(x, fn, target.Object() != invariant, target.Object() == cover); err != nil {
					return err
				}
				continue
			case start, group:
			default:
				return at(setup, x.Pos(), "unsupported scenario registration")
			}
			label, ok := literal(args[1])
			if !ok {
				return at(setup, x.Pos(), "need a constant actor name")
			}
			if !c.actors[fn] {
				c.actors[fn] = true
				c.functions = append(c.functions, fn)
			}
			if target.Object() == start {
				if label == "" {
					label = fmt.Sprintf("actor%d", len(c.entries))
				}
				c.entries = append(c.entries, entry{x, fn, label})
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
					c.entries = append(c.entries, entry{x, fn, fmt.Sprintf("%s[%d]", label, i)})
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

func (c *compiler) emitWorld() {
	c.line("type %s struct{Shared struct{", c.world)
	for _, v := range c.shared {
		if c.mutex.typ != nil && types.Identical(c.mutex.typ, v.typ) {
			c.line("%s bool", v.field)
		} else {
			c.line("%s %s", v.field, v.typ.Underlying())
		}
	}
	c.line("};Actors [%d]%s}", len(c.entries), c.name)
	c.line("func(w *%s) HasShared()bool{return %t}", c.world, len(c.shared) > 0)
	c.line("func(w *%s) Init(){", c.world)
	for _, v := range c.shared {
		if v.initial != nil {
			c.line("w.Shared.%s=%s", v.field, c.expr(v.initial))
		}
	}
	c.line("}")
}
