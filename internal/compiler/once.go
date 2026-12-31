package compiler

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

type onceOps struct {
	typ   types.Type
	do    types.Object
	calls map[*ssa.Call]initializerCall
}

type initializerCall struct {
	callback *ssa.Function
	state    *cell
	gate     int
}

func onceMethods(prog *ssa.Program) onceOps {
	pkg := prog.ImportedPackage("sync")
	if pkg == nil {
		return onceOps{}
	}
	t := pkg.Pkg.Scope().Lookup("Once").Type()
	return onceOps{t, syncMethod(t, "Do"), map[*ssa.Call]initializerCall{}}
}

func (c *compiler) isOnce(t types.Type) bool {
	return c.once.typ != nil && types.Identical(t, c.once.typ)
}

// The gate and the callback use the same caller spills. Keep separate
// continuations for entering Do and returning from its initializer.
func (c *compiler) onceCall(x *ssa.Call) error {
	args := x.Call.Args
	v := c.cells[args[0]]
	if v == nil || !c.isOnce(v.typ) || !c.bindFunction(args[1], args[1]) || c.callbacks[args[1]] == nil {
		return at(x.Parent(), x.Pos(), "need a fixed Once and initializer")
	}
	fn := c.callbacks[args[1]]
	if !slices.Contains(c.functions, fn) {
		c.functions = append(c.functions, fn)
	}
	gate := c.newPC()
	c.offers = append(c.offers, offer{x, gate, "Once.Do", 1})
	c.blocked[gate] = v
	c.once.calls[x] = initializerCall{fn, v, gate}
	c.calls[fn] = append(c.calls[fn], x)
	c.pc[x] = c.newPC()
	return nil
}

// Until panic unwinding closes the gate, only admit callback operations
// that can return normally or pause. Check the resolved cells after scan.
func (c *compiler) validateOnce() error {
	for _, g := range c.offers {
		x, ok := g.ins.(*ssa.Call)
		if !ok {
			continue
		}
		fn := c.once.calls[x].callback
		if fn == nil {
			continue
		}
		for _, b := range fn.Blocks {
			for _, ins := range c.code(b) {
				switch v := ins.(type) {
				case *ssa.DebugRef, *ssa.Phi, *ssa.If, *ssa.Jump, *ssa.Return, *ssa.FieldAddr, *ssa.ChangeType, *ssa.Convert:
					continue
				case *ssa.UnOp:
					if v.Op != token.ARROW && c.nilCheck(ins) == nil {
						continue
					}
				case *ssa.Store:
					if c.nilCheck(ins) == nil {
						continue
					}
				case *ssa.BinOp:
					if plainBinary(v) {
						continue
					}
				case *ssa.Call:
					if k, _, _ := c.atomicOp(v); k != "" {
						continue
					}
					if f := c.callee(v); f != nil && f.Object() == c.step {
						continue
					}
				}
				return at(fn, ins.Pos(), "need a returning Once initializer")
			}
		}
	}
	return nil
}
