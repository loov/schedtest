package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

func wordType(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Info()&(types.IsBoolean|types.IsInteger) != 0
}

// A direct arithmetic leaf can run entirely between scheduling points.
// Prove this from its SSA, including the body of a generic instance.
// Exclude division and shifts, which can panic for some operands.
func (e *emitter) leaf(fn *ssa.Function) bool {
	if fn == nil || fn.Parent() != nil || fn.Signature.Recv() != nil || len(fn.FreeVars) != 0 || len(fn.Blocks) != 1 || fn.Signature.Results().Len() != 1 {
		return false
	}
	decl := fn
	if origin := fn.Origin(); origin != nil {
		decl = origin
	}
	if decl.Pkg != e.root.Pkg || !wordType(fn.Signature.Results().At(0).Type()) {
		return false
	}
	for _, p := range fn.Params {
		if !wordType(p.Type()) {
			return false
		}
	}
	for _, ins := range fn.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Return:
		case *ssa.BinOp:
			if !wordType(x.X.Type()) || !wordType(x.Y.Type()) || !wordType(x.Type()) {
				return false
			}
			switch x.Op {
			case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT, token.EQL, token.NEQ, token.LSS, token.GTR, token.LEQ, token.GEQ:
			default:
				return false
			}
		case *ssa.UnOp:
			if !wordType(x.X.Type()) || !wordType(x.Type()) || (x.Op != token.SUB && x.Op != token.NOT && x.Op != token.XOR) {
				return false
			}
		case *ssa.Convert:
			if !wordType(x.X.Type()) || !wordType(x.Type()) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// The generated call and its instruction charge must describe the
// same implementation, including when a variant replaces the callee.
type leafCall struct {
	name string
	cost int
}

func (b *body) isLeaf(call *ssa.Call) bool {
	_, ok := b.leaves[call]
	return ok
}

func (e *emitter) planLeaves(b *body) {
	for _, ins := range b.code {
		call, ok := ins.(*ssa.Call)
		if !ok || b.results[call] != nil {
			continue
		}
		fn := e.directTarget(call)
		var leaf leafCall
		switch {
		case fn == call.Call.Value && bitCall(call):
			e.bits = true
			leaf.name = pattern("@bits.") + fn.Name()
		case e.leaf(fn):
			leaf.name = e.leafName(fn)
			leaf.cost = len(fn.Blocks[0].Instrs)
		default:
			continue
		}
		if b.leaves == nil {
			b.leaves = map[*ssa.Call]leafCall{}
		}
		b.leaves[call] = leaf
	}
}

func (e *emitter) leafName(fn *ssa.Function) string {
	i := slices.Index(e.leaves, fn)
	if i < 0 {
		i = len(e.leaves)
		e.leaves = append(e.leaves, fn)
	}
	return Fragment("@leaf%dSSA", i)
}

// Use one typed local per result. Reusing an expression at every use
// would duplicate work and can grow exponentially for repeated squaring.
func (e *emitter) emitLeaf(i int, fn *ssa.Function) {
	names := map[ssa.Value]string{}
	var params []string
	for j, p := range fn.Params {
		names[p] = fmt.Sprintf("x%d", j)
		params = append(params, names[p]+" "+p.Type().String())
	}
	e.line("func @leaf%dSSA(%s)%s{", i, strings.Join(params, ","), fn.Signature.Results().At(0).Type())
	arg := func(v ssa.Value) string {
		if c, ok := v.(*ssa.Const); ok {
			return c.Value.ExactString()
		}
		if n := names[v]; n != "" {
			return n
		}
		fail(fn, nil, "unknown leaf operand")
		return ""
	}
	for _, ins := range fn.Blocks[0].Instrs {
		var expr string
		switch x := ins.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.BinOp, *ssa.UnOp, *ssa.Convert:
			expr = arithmetic(ins, arg)
		case *ssa.Return:
			e.line("return %s", arg(x.Results[0]))
			continue
		default:
			fail(fn, ins, "unsupported leaf instruction")
		}
		v := ins.(ssa.Value)
		name := fmt.Sprintf("x%d", len(names))
		names[v] = name
		e.line("var %s %s=%s;_=%s", name, v.Type(), expr, name)
	}
	e.line("}")
}

// Even a straight-line chain of additions can double a string on
// every instruction. Check the combined length before allocating,
// including in case setup, after a helper call or inside a check.
const ConcatLimit = "model: string concatenation exceeds model allocation limit"

var concatLimit = Fragment(`@st.Limitation(%q)`, ConcatLimit)

func concatenates(x *ssa.BinOp) bool {
	return x.Op == token.ADD && types.Identical(x.Type(), types.Typ[types.String])
}

func textOverflow(x *ssa.BinOp, arg func(ssa.Value) string) string {
	return TextOverflow(arg(x.X), arg(x.Y))
}

func TextOverflow(a, b string) string {
	return Fragment("int64(len(%s))+int64(len(%s))>@st.MaxText", a, b)
}

// SSA propagates constants through variables. In Go source, converting
// the literal 257 to uint8 is an error, whereas converting an int holding
// 257 gives 1. Restore the operand's type and nonconstant semantics before
// arithmetic, conversion or indexing, including after inlining a call.
func runtimeOperand(v ssa.Value, arg func(ssa.Value) string) string {
	if c, ok := v.(*ssa.Const); ok && wordType(c.Type().Underlying()) {
		return Fragment("@valueSSA[%s](%s)", c.Type().Underlying(), arg(c))
	}
	return arg(v)
}

func arithmetic(ins ssa.Instruction, arg func(ssa.Value) string) string {
	operand := func(v ssa.Value) string { return runtimeOperand(v, arg) }
	switch x := ins.(type) {
	case *ssa.BinOp:
		return fmt.Sprintf("%s %s %s", operand(x.X), x.Op, operand(x.Y))
	case *ssa.UnOp:
		return fmt.Sprintf("%s(%s)", x.Op, operand(x.X))
	case *ssa.Convert:
		return fmt.Sprintf("%s(%s)", x.Type().Underlying(), operand(x.X))
	}
	panic("not an arithmetic operation")
}
