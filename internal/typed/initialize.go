package typed

import (
	"go/constant"
	"go/token"
	"go/types"
	"slices"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// Generic instantiation can leave an integral float or complex value
// in an integer SSA constant. Use its Go type for folding, bounds,
// emitted literals and panic reports.
func normalized(k *ssa.Const) *ssa.Const {
	if k != nil && k.Value != nil && k.Value.Kind() != constant.Int {
		if b, ok := k.Type().Underlying().(*types.Basic); ok && b.Info()&types.IsInteger != 0 {
			return ssa.NewConst(constant.ToInt(k.Value), k.Type())
		}
	}
	return k
}

func (c *compiler) known(v ssa.Value) *ssa.Const {
	if k, ok := v.(*ssa.Const); ok {
		return normalized(k)
	}
	return normalized(c.constants[v])
}

// Setup calls share a budget. Acyclic calls can bind their parameters
// directly because each function has at most one active invocation.
// Allocations are fresh even when the same helper runs multiple times.
type initializer struct {
	laneDeclaration, inferLanes types.Object
	*compiler
	budget       int
	stack        []*ssa.Function
	scenario     map[ssa.Value]bool
	start, group types.Object
	conditions   map[types.Object]condition
}

func (s *initializer) helper(x *ssa.Call, fn *ssa.Function) error {
	decl := fn
	if f := fn.Origin(); f != nil {
		decl = f
	}
	if decl.Pkg != s.pkg || decl.Parent() != nil || len(fn.FreeVars) != 0 || len(fn.Blocks) == 0 || fn.Signature.Variadic() || fn.Signature.Results().Len() > 1 || len(fn.Params) != len(x.Call.Args) {
		return at(x.Parent(), x.Pos(), "need a local setup helper")
	}
	if slices.Contains(s.stack, fn) || len(s.stack) >= 32 {
		return at(x.Parent(), x.Pos(), "recursive or deep setup call")
	}
	if err := s.order(fn); err != nil {
		return err
	}
	for i, arg := range x.Call.Args {
		p := fn.Params[i]
		s.scenario[p] = s.scenario[arg]
		s.constants[p] = s.known(arg)
		s.cells[p] = s.value(arg)
		if !s.scenario[p] && s.constants[p] == nil && s.cells[p] == nil {
			return at(x.Parent(), x.Pos(), "unknown setup argument")
		}
	}
	return s.walk(fn, x)
}

func (s *initializer) walk(fn *ssa.Function, call *ssa.Call) error {
	c := s.compiler
	s.stack = append(s.stack, fn)
	defer func() { s.stack = s.stack[:len(s.stack)-1] }()
	var pred *ssa.BasicBlock
	block := fn.Blocks[0]
	for {
		s.budget -= len(block.Instrs)
		if s.budget < 0 {
			return at(fn, block.Instrs[0].Pos(), "setup exceeds expansion budget")
		}
		if pred != nil {
			// Phi assignments use the old values, even on a loop back edge.
			next := map[ssa.Value]*ssa.Const{}
			edgeMoves(pred, block, func(p *ssa.Phi, v ssa.Value) { next[p] = c.known(v) })
			for p, k := range next {
				if k == nil || !scalar(p.Type()) {
					return at(fn, p.Pos(), "need a constant scalar at setup join")
				}
				c.constants[p] = k
			}
		}
		pred = block
		for _, ins := range c.code(block) {
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.Phi:
				continue
			case *ssa.Return:
				if len(x.Results) == 1 {
					v := x.Results[0]
					c.cells[call] = c.cells[v]
					c.constants[call] = c.known(v)
					if c.cells[call] == nil && c.constants[call] == nil {
						return at(fn, x.Pos(), "unknown setup result")
					}
				}
				return nil
			case *ssa.Jump:
				block = pred.Succs[0]
			case *ssa.If:
				k := c.known(x.Cond)
				if k == nil {
					return at(fn, x.Cond.Pos(), "need a constant setup condition")
				}
				block = pred.Succs[1]
				if constant.BoolVal(k.Value) {
					block = pred.Succs[0]
				}
			default:
				if v, ok := ins.(ssa.Value); ok {
					delete(c.cells, v)
					delete(c.constants, v)
					if k := c.fold(v); k != nil {
						c.constants[v] = k
						continue
					}
				}
				if err := s.instruction(ins); err != nil {
					return err
				}
			}
		}
	}
}

func (c *compiler) fold(v ssa.Value) *ssa.Const {
	if !scalar(v.Type()) {
		return nil
	}
	switch x := v.(type) {
	case *ssa.Call:
		if lengthOf(x) {
			if str, ok := literal(c.known(x.Call.Args[0])); ok {
				return ssa.NewConst(constant.MakeInt64(int64(len(str))), x.Type())
			}
		}
		if n, ok := c.size(x); ok {
			return ssa.NewConst(constant.MakeInt64(int64(n)), x.Type())
		}
	case *ssa.UnOp:
		switch x.Op {
		case token.SUB, token.NOT, token.XOR:
			if k := c.known(x.X); k != nil {
				return setupConstant(constant.UnaryOp(x.Op, k.Value, 0), x.Type())
			}
		case token.MUL:
			if storage := c.cells[x.X]; storage != nil {
				if storage.input != "" {
					return nil
				}
				if storage.initial != nil {
					return storage.initial
				}
				if textType(x.Type()) {
					return ssa.NewConst(constant.MakeString(""), x.Type())
				}
				if types.Identical(x.Type().Underlying(), types.Typ[types.Bool]) {
					return ssa.NewConst(constant.MakeBool(false), x.Type())
				}
				return ssa.NewConst(constant.MakeInt64(0), x.Type())
			}
		}
	case *ssa.ChangeType:
		if k := c.known(x.X); k != nil {
			return ssa.NewConst(k.Value, x.Type())
		}
	case *ssa.Convert:
		if k := c.known(x.X); k != nil && wordScalar(x.X.Type()) && wordScalar(x.Type()) {
			return setupConstant(k.Value, x.Type())
		}
	case *ssa.BinOp:
		a, b := c.known(x.X), c.known(x.Y)
		if a == nil || b == nil || !plainBinary(x) {
			return nil
		}
		switch x.Op {
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			return ssa.NewConst(constant.MakeBool(constant.Compare(a.Value, x.Op, b.Value)), x.Type())
		}
		return setupConstant(constant.BinaryOp(a.Value, x.Op, b.Value), x.Type())
	}
	return nil
}

func setupConstant(v constant.Value, t types.Type) *ssa.Const {
	k := fixed.SetupConstant(v, t.Underlying())
	return ssa.NewConst(k.Value, t)
}

func (s *initializer) value(v ssa.Value) *cell {
	if fn, ok := v.(*ssa.Function); ok {
		if (functionPackage(fn) != s.pkg && !fixed.CondThunk(fn)) || len(fn.FreeVars) != 0 {
			return nil
		}
		return &cell{typ: fn.Type(), body: closure{fn: fn}}
	}
	return s.cells[v]
}
