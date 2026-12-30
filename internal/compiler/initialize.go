package compiler

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Give each result its own typed local in machineSSA. Setup runs once
// per machine, and no input expression survives into a search step.
func (s *setup) local(at ssa.Instruction, t types.Type) *caseValue {
	if !scalar(t) {
		fail(s.root, at, "need a scalar setup value")
	}
	name := fmt.Sprintf("v%d", len(s.initVars))
	s.initVars = append(s.initVars, t)
	return &caseValue{s.root.Params[1], t, name}
}

func (s *setup) expr(at ssa.Instruction, v ssa.Value) string {
	if scalar(v.Type()) {
		switch x := v.(type) {
		case *caseValue:
			return x.expr
		case *ssa.Const:
			return x.Value.ExactString()
		}
	}
	fail(s.root, at, "unknown scalar setup operand")
	return ""
}

func (s *setup) compute(ins ssa.Instruction) ssa.Value {
	arg := func(v ssa.Value) string { return s.expr(ins, v) }
	var expr string
	switch x := ins.(type) {
	case *ssa.Call:
		fn, ok := x.Call.Value.(*ssa.Function)
		if !ok || !s.leaf(fn) || s.intrinsic == nil || s.intrinsic(fn) {
			fail(s.root, x, "need a direct arithmetic setup helper")
		}
		var args []string
		for _, v := range x.Call.Args {
			args = append(args, arg(v))
		}
		expr = s.leafName(fn) + "(" + strings.Join(args, ",") + ")"
	case *ssa.BinOp:
		if concatenates(x) {
			s.initCode = append(s.initCode, fmt.Sprintf("if %s{return m,%s}", textOverflow(x, arg), concatLimit))
		}
		switch x.Op {
		case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT, token.EQL, token.NEQ, token.LSS, token.GTR, token.LEQ, token.GEQ:
		case token.QUO, token.REM:
			if d, ok := x.Y.(*ssa.Const); !ok || constant.Sign(d.Value) == 0 {
				fail(s.root, x, "need nonzero constant setup divisor")
			}
		default:
			fail(s.root, x, "unsupported setup arithmetic")
		}
		expr = arithmetic(x, arg)
	case *ssa.UnOp:
		switch x.Op {
		case token.SUB, token.NOT, token.XOR:
		default:
			fail(s.root, x, "unsupported setup unary operation")
		}
		expr = arithmetic(x, arg)
	case *ssa.Convert:
		if !integer(x.X.Type()) || !integer(x.Type()) {
			fail(s.root, x, "need integer setup conversion")
		}
		expr = arithmetic(x, arg)
	default:
		fail(s.root, ins, "unsupported use of case value in setup")
	}
	v := s.local(ins, ins.(ssa.Value).Type())
	s.initCode = append(s.initCode, v.expr+"="+expr)
	return v
}
