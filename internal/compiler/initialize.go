package compiler

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"runtime"
	"slices"
	"unicode/utf8"

	"golang.org/x/tools/go/ssa"
)

// Instantiation can change the type without converting the value,
// as in T('β') for T ~string or T(3.0) for T ~int. Apply the Go
// conversion before folding, comparing or emitting the constant.
func normalized(k *ssa.Const) *ssa.Const {
	if k == nil || k.Value == nil {
		return k
	}
	b, ok := k.Type().Underlying().(*types.Basic)
	if !ok {
		return k
	}
	if b.Info()&types.IsInteger != 0 && k.Value.Kind() != constant.Int {
		return ssa.NewConst(constant.ToInt(k.Value), k.Type())
	}
	if b.Kind() == types.String && k.Value.Kind() == constant.Int {
		n, ok := constant.Int64Val(k.Value)
		if !ok || n < 0 || n > utf8.MaxRune {
			n = utf8.RuneError
		}
		return ssa.NewConst(constant.MakeString(string(rune(n))), k.Type())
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
	mutableSlots                map[*cell]bool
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
			type move struct {
				dst      *ssa.Phi
				constant *ssa.Const
				value    *cell
			}
			var moves []move
			edgeMoves(pred, block, func(p *ssa.Phi, v ssa.Value) {
				moves = append(moves, move{p, c.known(v), c.cells[v]})
			})
			for _, m := range moves {
				// The static walk knows the incoming edge. A fresh loop
				// variable may already have been captured by another actor.
				if p, ok := m.dst.Type().Underlying().(*types.Pointer); ok {
					if m.value == nil || !scalar(p.Elem()) || !types.Identical(p.Elem(), m.value.typ) {
						return at(fn, m.dst.Pos(), "need a bound scalar address at setup join")
					}
				} else if !scalar(m.dst.Type()) || m.constant == nil && (m.value == nil || m.value.input == "") {
					return at(fn, m.dst.Pos(), "need a scalar at setup join")
				}
				c.constants[m.dst], c.cells[m.dst] = m.constant, m.value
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
					join, err := s.branch(pred)
					if err != nil {
						return err
					}
					block, pred = join, nil
					continue
				}
				block = pred.Succs[1]
				if constant.BoolVal(k.Value) {
					block = pred.Succs[0]
				}
			default:
				if err := s.evaluate(ins); err != nil {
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
		if a == nil || b == nil {
			return nil
		}
		if x.Op == token.QUO || x.Op == token.REM {
			if !wordScalar(x.Type()) || constant.Sign(b.Value) == 0 {
				return nil
			}
			op := x.Op
			if op == token.QUO {
				op = token.QUO_ASSIGN
			} // integer division
			return setupConstant(constant.BinaryOp(a.Value, op, b.Value), x.Type())
		}
		if !plainBinary(x) {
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

// setupConstant converts an untyped result to its Go width. Truncate
// after each operation, before testing a branch or using an array index.
func setupConstant(v constant.Value, t types.Type) *ssa.Const {
	if b, ok := t.Underlying().(*types.Basic); ok && b.Info()&types.IsInteger != 0 {
		bits := uint(types.SizesFor("gc", runtime.GOARCH).Sizeof(t.Underlying())) * 8
		modulus := constant.Shift(constant.MakeInt64(1), token.SHL, bits)
		mask := constant.BinaryOp(modulus, token.SUB, constant.MakeInt64(1))
		v = constant.BinaryOp(v, token.AND, mask)
		if t.Underlying().(*types.Basic).Info()&types.IsUnsigned == 0 && constant.BitLen(v) == int(bits) {
			v = constant.BinaryOp(v, token.SUB, modulus)
		}
	}
	return ssa.NewConst(v, t)
}

func (s *initializer) value(v ssa.Value) *cell {
	if fn, ok := v.(*ssa.Function); ok {
		if (functionPackage(fn) != s.pkg && !condThunk(fn)) || len(fn.FreeVars) != 0 {
			return nil
		}
		return &cell{typ: fn.Type(), body: closure{fn: fn}}
	}
	return s.cells[v]
}

// Init uses typed Go locals for values that depend on the input. Each
// executed operation gets its own destination, including repeated calls
// to the same setup helper and iterations of a statically bounded loop.
func (s *initializer) local(t types.Type) string {
	name := fmt.Sprintf("u%d", len(s.initVars))
	s.initVars = append(s.initVars, t)
	return name
}

func (s *initializer) operand(v ssa.Value) string {
	if k := s.known(v); k != nil && scalar(k.Type()) {
		return s.expr(k)
	}
	if cell := s.cells[v]; cell != nil && scalar(v.Type()) {
		return cell.input
	}
	return ""
}

func (s *initializer) expression(v ssa.Value) bool {
	if !scalar(v.Type()) {
		return false
	}
	var expr string
	switch x := v.(type) {
	case *ssa.Convert:
		if !wordScalar(x.X.Type()) || !wordScalar(x.Type()) {
			return false
		}
		expr = s.operand(x.X)
		if expr != "" {
			expr = fmt.Sprintf("%s(%s)", x.Type().Underlying(), expr)
		}
	case *ssa.ChangeType:
		expr = s.operand(x.X)
	case *ssa.UnOp:
		if x.Op != token.SUB && x.Op != token.NOT && x.Op != token.XOR {
			return false
		}
		expr = s.operand(x.X)
		if expr != "" {
			expr = x.Op.String() + " " + expr
		}
	case *ssa.BinOp:
		a, b := s.operand(x.X), s.operand(x.Y)
		if a == "" || b == "" {
			return false
		}
		if x.Op == token.QUO || x.Op == token.REM {
			k := s.known(x.Y)
			if k == nil || constant.Sign(k.Value) == 0 {
				return false
			}
		} else if s.inputType != "" && x.Op == token.ADD && textType(x.Type()) {
			s.initCode = append(s.initCode, Fragment("if %s{return 0,@st.Limitation(%q)}", textOverflow(a, b), concatLimit))
		} else if !plainBinary(x) {
			return false
		}
		expr = a + " " + x.Op.String() + " " + b
	}
	if expr == "" {
		return false
	}
	dst := s.local(v.Type())
	s.initCode = append(s.initCode, dst+"="+expr)
	s.cells[v] = &cell{typ: v.Type(), input: dst}
	return true
}

func (s *initializer) evaluate(ins ssa.Instruction) error {
	if x, ok := ins.(*ssa.Call); ok {
		if _, controlled := s.controls[x]; controlled {
			return at(x.Parent(), x.Pos(), "configured call in setup")
		}
	}
	if v, ok := ins.(ssa.Value); ok {
		delete(s.cells, v)
		delete(s.constants, v)
		if k := s.fold(v); k != nil {
			s.constants[v] = k
			return nil
		}
		if s.expression(v) {
			return nil
		}
	}
	return s.instruction(ins)
}
