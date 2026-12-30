package typed

import (
	"go/token"
	"go/types"

	codegen "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// Propagated SSA constants were not necessarily constant expressions
// in Go. Restore a typed operand before computing a narrow result or
// converting out of range. Keep temporaries inside their own block so
// a continuation never jumps over a declaration.
func (c *compiler) operand(v ssa.Value, name string) string {
	_, known := v.(*ssa.Const)
	if call, ok := v.(*ssa.Call); ok {
		_, known = c.size(call)
	}
	if !known {
		return c.expr(v)
	}
	c.line("var %s %s=%s", name, v.Type().Underlying(), c.expr(v))
	return name
}

func (c *compiler) arithmetic(ins ssa.Instruction) {
	c.line("{")
	switch x := ins.(type) {
	case *ssa.Convert:
		if _, slice := x.X.Type().Underlying().(*types.Slice); slice {
			v := c.cells[x.X]
			c.line("%s=string(%s[%d:%d])", c.vars[x], v.backing.reference(), v.offset, v.offset+len(v.members))
			if c.memory && len(c.gaps) > 0 {
				c.line("acted=true")
			}
		} else {
			c.line("%s=%s(%s)", c.vars[x], x.Type().Underlying(), c.operand(x.X, "input"))
		}
	case *ssa.UnOp:
		c.line("%s=%s %s", c.vars[x], x.Op, c.operand(x.X, "input"))
	case *ssa.BinOp:
		if c.nodes.compare(x) {
			c.line("%s=%s %s %s", c.vars[x], c.nodeExpr(x.X), x.Op, c.nodeExpr(x.Y))
			break
		}
		if c.compareReferences(x) {
			c.line("%s=&%s %s &%s", c.vars[x], c.cells[x.X].reference(), x.Op, c.cells[x.Y].reference())
			break
		}
		if v := nilOperand(x); c.boxes[v] {
			c.line("%s=%s.Kind %s 0", c.vars[x], c.vars[v], x.Op)
			break
		}
		if v := nilOperand(x); c.nullableReference(v) {
			c.line("%s=%s %s 0", c.vars[x], c.vars[v], x.Op)
			break
		}
		lhs, rhs := c.operand(x.X, "left"), c.operand(x.Y, "right")
		switch x.Op {
		case token.ADD:
			if textType(x.Type()) {
				c.line("if %s{", codegen.TextOverflow(lhs, rhs))
				if c.observers[x.Parent()] {
					c.line("panic(%s)", codegen.Fragment("@st.Limitation(%q)", codegen.ConcatLimit))
				} else {
					c.fail(fault{limit: true, text: codegen.ConcatLimit})
				}
				c.line("}")
			}
		case token.QUO, token.REM:
			c.runtimeError(x, rhs+"==0", "integer divide by zero")
		case token.SHL, token.SHR:
			if x.Y.Type().Underlying().(*types.Basic).Info()&types.IsUnsigned == 0 {
				c.runtimeError(x, rhs+"<0", "negative shift amount")
			}
		}
		c.line("%s=%s %s %s", c.vars[x], lhs, x.Op, rhs)
	}
	c.line("}")
}

func (c *compiler) runtimeError(ins ssa.Instruction, condition, reason string) {
	c.line("if %s{", condition)
	c.fail(fault{text: codegen.AssertionPrefix(ins.Parent(), ins.Pos()) + "runtime error: " + reason, panicType: "runtime.errorString"})
	c.line("}")
}

func extremum(x *ssa.Call) string {
	b, ok := x.Call.Value.(*ssa.Builtin)
	if !ok || !scalar(x.Type()) {
		return ""
	}
	switch b.Object() {
	case types.Universe.Lookup("min"), types.Universe.Lookup("max"):
		return b.Name()
	}
	return ""
}
