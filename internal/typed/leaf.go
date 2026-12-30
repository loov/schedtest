package typed

import (
	"fmt"
	"go/token"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Arithmetic leaves cannot suspend or fault. Keep them as Go calls so
// the Go compiler can inline them in both loops and scenario checks.
func arithmeticLeaf(fn *ssa.Function) bool {
	if len(fn.Blocks) != 1 || len(fn.FreeVars) != 0 || fn.Signature.Variadic() || fn.Signature.Results().Len() != 1 || !scalar(fn.Signature.Results().At(0).Type()) {
		return false
	}
	for _, p := range fn.Params {
		if !scalar(p.Type()) {
			return false
		}
	}
	for _, ins := range fn.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Return:
		case *ssa.Call:
			if extremum(x) == "" {
				return false
			}
		case *ssa.Convert:
			if !wordScalar(x.X.Type()) || !wordScalar(x.Type()) {
				return false
			}
		case *ssa.UnOp:
			if x.Op != token.NOT && x.Op != token.SUB && x.Op != token.XOR {
				return false
			}
		case *ssa.BinOp:
			if !plainBinary(x) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func plainBinary(x *ssa.BinOp) bool {
	if !scalar(x.X.Type()) || !scalar(x.Y.Type()) {
		return false
	}
	if textType(x.X.Type()) && x.Op == token.ADD {
		return false
	}
	switch x.Op {
	case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT, token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	}
	return false
}

func (c *compiler) leaf(x *ssa.Call) error {
	fn := c.callee(x)
	i := slices.Index(c.leaves, fn)
	if i < 0 {
		i = len(c.leaves)
		c.leaves = append(c.leaves, fn)
		c.observers[fn] = true
		if err := c.scan(fn); err != nil {
			return err
		}
	}
	c.variable(x)
	c.direct[x] = i
	return nil
}

// Include the return to the caller in the instruction budget, just
// like the dispatcher's pop. Debug references have no execution cost.
func leafCost(fn *ssa.Function) int {
	cost := 1
	for _, ins := range fn.Blocks[0].Instrs {
		if _, ok := ins.(*ssa.DebugRef); !ok {
			cost++
		}
	}
	return cost
}

func (c *compiler) emitLeaves() {
	for i, fn := range c.leaves {
		var params []string
		for _, p := range fn.Params {
			params = append(params, fmt.Sprintf("%s %s", c.vars[p], c.localType(p)))
		}
		c.line("func(w *%s) leaf%d(%s)%s{", c.world, i, strings.Join(params, ","), fn.Signature.Results().At(0).Type().Underlying())
		for _, ins := range fn.Blocks[0].Instrs {
			if v, ok := ins.(ssa.Value); ok && c.vars[v] != "_" {
				c.line("var %s %s", c.vars[v], c.localType(v))
			}
			if ret, ok := ins.(*ssa.Return); ok {
				c.line("return %s", c.expr(ret.Results[0]))
			} else {
				c.instruction(ins, nil)
			}
		}
		c.line("}")
	}
}

func (c *compiler) emitLeaf(x *ssa.Call, i int) {
	if !c.observers[x.Parent()] && c.depth == c.limit {
		c.line("if int(depth)==%d{*s=%s{pc:%d};return}", c.limit, c.name, c.lastPC+2)
	}
	var args []string
	for _, a := range x.Call.Args {
		args = append(args, c.expr(a))
	}
	c.line("%s=w.leaf%d(%s)", c.vars[x], i, strings.Join(args, ","))
}
