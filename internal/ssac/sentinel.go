package ssac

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

func (e *emitter) compareErrors(ins ssa.Instruction) (bool, bool) {
	var a, b ssa.Value
	negate := false
	switch x := ins.(type) {
	case *ssa.BinOp:
		if x.Op != token.EQL && x.Op != token.NEQ {
			return false, false
		}
		a, b, negate = x.X, x.Y, x.Op == token.NEQ
	case *ssa.Call:
		fn, ok := x.Call.Value.(*ssa.Function)
		if !ok || fn.Pkg == nil || fn.Pkg.Pkg.Path() != "errors" || fn.Object() == nil || fn.Pkg.Pkg.Scope().Lookup("Is") != fn.Object() || e.controlled(x) {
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
	equal, known := e.sameError(left, right)
	return equal != negate, known
}

// Check the original use list before omitting a load. An error that
// escapes a direct comparison still needs an interface representation.
func (p *expansion) sentinel(ins ssa.Instruction, args map[ssa.Value]ssa.Value) bool {
	if p.e.sameError == nil {
		return false
	}
	if load, ok := ins.(*ssa.UnOp); ok {
		g, ok := errorOperand(load)
		if !ok {
			return false
		}
		if _, known := p.e.sameError(g, g); !known {
			return false
		}
		for _, use := range *load.Referrers() {
			if _, debug := use.(*ssa.DebugRef); debug {
				continue
			}
			if _, ok := p.e.compareErrors(use); !ok {
				fail(load.Parent(), use, "unsupported sentinel use")
			}
		}
		p.elided[p.block]++
		return true
	}
	result, ok := p.e.compareErrors(ins)
	if !ok {
		return false
	}
	v := ins.(ssa.Value)
	value := ssa.NewConst(constant.MakeBool(result), v.Type())
	if args != nil {
		args[v] = value
		p.elided[p.block]++
	} else {
		p.results[v] = value
		p.code = append(p.code, ins)
	}
	return true
}
