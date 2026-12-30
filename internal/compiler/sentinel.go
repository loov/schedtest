package compiler

import (
	"go/constant"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// The model knows identities only for some error globals. A nil global
// here represents the nil error interface, never a typed nil pointer.
func errorOperand(v ssa.Value) (*ssa.Global, bool) {
	switch x := v.(type) {
	case *ssa.Const:
		return nil, x.IsNil() && types.Identical(x.Type(), types.Universe.Lookup("error").Type())
	case *ssa.UnOp:
		g, ok := x.X.(*ssa.Global)
		return g, ok && x.Op == token.MUL
	}
	return nil, false
}

// ErrorIdentity reports equality only for two proven error identities.
type ErrorIdentity func(*ssa.Global, *ssa.Global) (equal, known bool)

func (same ErrorIdentity) compare(ins ssa.Instruction, callee func(*ssa.Call) *ssa.Function) (bool, bool) {
	var a, b ssa.Value
	negate := false
	switch x := ins.(type) {
	case *ssa.BinOp:
		if x.Op != token.EQL && x.Op != token.NEQ {
			return false, false
		}
		a, b, negate = x.X, x.Y, x.Op == token.NEQ
	case *ssa.Call:
		fn := callee(x)
		if fn == nil || fn.Pkg == nil || fn.Pkg.Pkg.Path() != "errors" || fn.Object() == nil || fn.Pkg.Pkg.Scope().Lookup("Is") != fn.Object() {
			return false, false
		}
		a, b = x.Call.Args[0], x.Call.Args[1]
	default:
		return false, false
	}
	left, l := errorOperand(a)
	right, r := errorOperand(b)
	if !l || !r || left == nil && right == nil {
		return false, false
	}
	equal, known := same(left, right)
	return equal != negate, known
}

// Fold recognizes comparisons and the loads they consume. A nil
// constant with ok set means the load has no other observable use.
// A call redirected by a configuration must use its actual target.
func (same ErrorIdentity) Fold(ins ssa.Instruction, callee func(*ssa.Call) *ssa.Function) (*ssa.Const, bool) {
	if same == nil {
		return nil, false
	}
	if load, ok := ins.(*ssa.UnOp); ok {
		g, ok := errorOperand(load)
		if !ok {
			return nil, false
		}
		if _, known := same(g, g); !known {
			return nil, false
		}
		for _, use := range *load.Referrers() {
			if _, debug := use.(*ssa.DebugRef); debug {
				continue
			}
			if _, ok := same.compare(use, callee); !ok {
				return nil, false
			}
		}
		return nil, true
	}
	result, ok := same.compare(ins, callee)
	if !ok {
		return nil, false
	}
	return ssa.NewConst(constant.MakeBool(result), ins.(ssa.Value).Type()), true
}

func (p *expansion) sentinel(ins ssa.Instruction, args map[ssa.Value]ssa.Value) bool {
	value, ok := p.e.sameError.Fold(ins, func(x *ssa.Call) *ssa.Function {
		if p.e.controlled(x) {
			return nil
		}
		return p.e.directTarget(x)
	})
	if !ok {
		return false
	}
	if value == nil {
		p.elided[p.block]++
		return true
	}
	v := ins.(ssa.Value)
	if args != nil {
		args[v] = value
		p.elided[p.block]++
	} else {
		p.results[v] = value
		p.code = append(p.code, ins)
	}
	return true
}
