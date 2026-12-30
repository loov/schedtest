package typed

import (
	"go/constant"
	"go/types"

	codegen "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

func (c *compiler) atomicOp(x ssa.CallInstruction) (kind, label string, storage *cell) {
	args := x.Common().Args
	if len(args) == 0 {
		return "", "", nil
	}
	v := c.cells[args[0]]
	if v == nil {
		return "", "", nil
	}
	kind, label = codegen.MatchAtomic(x, v.typ)
	return kind, label, v
}

// Initialization has no scheduling points. Load must see the latest
// store, including stores through a different alias of the same word.
func (c *compiler) initialAtomic(x *ssa.Call) bool {
	kind, _, dst := c.atomicOp(x)
	switch kind {
	case "Store":
		src := x.Call.Args[1]
		if v := c.cells[src]; v != nil && v.input != "" {
			dst.input, dst.initial = v.input, nil
			return true
		}
		k := c.known(src)
		if k == nil {
			return false
		}
		dst.initial, dst.input = k, ""
	case "Load":
		if dst.input != "" {
			c.cells[x] = &cell{typ: x.Type(), input: dst.input}
			return true
		}
		c.constants[x] = dst.initial
		if dst.initial == nil {
			v := constant.MakeInt64(0)
			if types.Identical(x.Type(), types.Typ[types.Bool]) {
				v = constant.MakeBool(false)
			}
			c.constants[x] = ssa.NewConst(v, x.Type())
		}
	default:
		return false
	}
	return true
}
