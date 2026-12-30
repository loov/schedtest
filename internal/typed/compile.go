// Package typed compiles a closed actor and its helpers to ordinary Go.
// The generated state can be copied at any choice. It has no dependencies
// on the compiler, the source files or a runtime representation of SSA.
package typed

import (
	"bytes"
	"fmt"
	"go/constant"
	"go/scanner"
	"go/token"
	"go/types"
	"slices"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// Compile emits declarations for a comparable snapshot named name. The
// zero value offers the actor's entry. Resume runs until the next choice
// or return. depth bounds the number of pending helper calls.
func Compile(setup *ssa.Function, name string, depth int) ([]byte, error) {
	if !token.IsIdentifier(name) || name == "_" || types.Universe.Lookup(name) != nil || depth < 1 || depth == int(^uint(0)>>1) {
		return nil, fmt.Errorf("invalid snapshot name or stack depth")
	}
	lib := setup.Prog.ImportedPackage("github.com/loov/schedtest")
	if lib == nil {
		return nil, at(setup, setup.Pos(), "missing schedtest import")
	}
	method := func(typ, name string) types.Object {
		obj := lib.Pkg.Scope().Lookup(typ)
		if obj == nil {
			return nil
		}
		m, _, _ := types.LookupFieldOrMethod(types.NewPointer(obj.Type()), false, lib.Pkg, name)
		return m
	}
	start, step, choose := method("Scenario", "Go"), method("Actor", "Step"), method("Actor", "Choose")
	fatal := method("Actor", "Fatal")
	if start == nil || step == nil || choose == nil || fatal == nil {
		return nil, at(setup, setup.Pos(), "missing schedtest actor methods")
	}
	actor, label, err := singleActor(setup, start)
	if err != nil {
		return nil, err
	}
	c := &compiler{
		name: name, depth: depth,
		step: step, choose: choose, fatal: fatal,
		omit: map[ssa.Instruction]bool{}, failures: map[*ssa.Call]string{},
		functions: []*ssa.Function{actor},
		offers:    []offer{{0, label, 1}},
		vars:      make(map[ssa.Value]string),
		blocks:    make(map[*ssa.BasicBlock]int),
		calls:     make(map[*ssa.Function][]*ssa.Call),
		pc:        make(map[*ssa.Call]int),
	}
	for i := 0; i < len(c.functions); i++ {
		if err := c.scan(c.functions[i]); err != nil {
			return nil, err
		}
	}
	return c.emit()
}

func singleActor(setup *ssa.Function, start types.Object) (*ssa.Function, string, error) {
	if len(setup.Blocks) != 1 || len(setup.Params) != 1 || setup.Signature.Results().Len() != 0 || len(setup.FreeVars) != 0 || setup.TypeParams().Len() != 0 {
		return nil, "", at(setup, setup.Pos(), "need a single actor setup")
	}
	var actor *ssa.Function
	var label string
	for _, ins := range setup.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Return:
			continue
		case *ssa.Call:
			target := x.Call.StaticCallee()
			if actor != nil || target == nil || target.Object() != start || x.Call.Args[0] != setup.Params[0] {
				break
			}
			name, ok := literal(x.Call.Args[1])
			fn, direct := x.Call.Args[2].(*ssa.Function)
			if !ok || !direct || fn.Pkg != setup.Pkg || len(fn.FreeVars) != 0 {
				break
			}
			actor, label = fn, name
			continue
		}
		return nil, "", at(setup, ins.Pos(), "need one Scenario.Go with a constant name and a closed actor")
	}
	if actor == nil {
		return nil, "", at(setup, setup.Pos(), "missing actor")
	}
	if label == "" {
		label = "actor0"
	}
	return actor, label, nil
}

type offer struct {
	pc    int
	label string
	count int
}

type compiler struct {
	out                 bytes.Buffer
	faults              []fault
	name                string
	depth               int
	step, choose, fatal types.Object
	omit                map[ssa.Instruction]bool
	failures            map[*ssa.Call]string
	functions           []*ssa.Function
	blocks              map[*ssa.BasicBlock]int
	vars                map[ssa.Value]string
	values              []ssa.Value
	pc                  map[*ssa.Call]int
	calls               map[*ssa.Function][]*ssa.Call
	offers              []offer
}

func at(fn *ssa.Function, pos token.Pos, why string) error {
	if !pos.IsValid() {
		pos = fn.Pos()
	}
	return &scanner.Error{Pos: fn.Prog.Fset.Position(pos), Msg: why}
}

func literal(x ssa.Value) (string, bool) {
	v, ok := x.(*ssa.Const)
	if !ok || v.Value == nil || v.Value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(v.Value), true
}

func scalar(t types.Type) bool {
	return types.Identical(t, types.Typ[types.Int]) || types.Identical(t, types.Typ[types.Bool])
}

// An ignored result still executes its call, but needs no local.
func (c *compiler) variable(v ssa.Value) {
	for _, use := range *v.Referrers() {
		if _, debug := use.(*ssa.DebugRef); !debug {
			c.vars[v] = fmt.Sprintf("v%d", len(c.values))
			c.values = append(c.values, v)
			return
		}
	}
	c.vars[v] = "_"
}

func (c *compiler) scan(fn *ssa.Function) error {
	if len(fn.Blocks) == 0 {
		return at(fn, fn.Pos(), "missing actor body")
	}
	// A private variadic literal can be folded before scanning its storage.
	for _, b := range fn.Blocks {
		for _, ins := range b.Instrs {
			x, ok := ins.(*ssa.Call)
			if !ok || x.Call.StaticCallee() == nil || x.Call.StaticCallee().Object() != c.fatal {
				continue
			}
			args := x.Call.Args
			if len(fn.Params) == 0 || args[0] != fn.Params[0] {
				return at(fn, x.Pos(), "need the current actor")
			}
			message := ""
			if v, ok := args[1].(*ssa.Const); !ok || !v.IsNil() {
				view, stores := fixed.LiteralArgs(args[1], x)
				if len(stores) != 1 {
					return at(fn, x.Pos(), "need a literal assertion")
				}
				box, ok := stores[0].Val.(*ssa.MakeInterface)
				if !ok || !types.Identical(box.X.Type(), types.Typ[types.String]) {
					return at(fn, x.Pos(), "need a string assertion")
				}
				message, ok = literal(box.X)
				if !ok {
					return at(fn, x.Pos(), "need a literal assertion")
				}
				fixed.OmitLiteral(view, stores, c.omit)
			}
			c.failures[x] = fixed.AssertionPrefix(fn, x.Pos()) + message
		}
	}
	for _, p := range fn.Params {
		if scalar(p.Type()) {
			c.variable(p)
		}
	}
	for _, b := range fn.Blocks {
		c.blocks[b] = len(c.blocks)
		for _, ins := range b.Instrs {
			if c.omit[ins] {
				continue
			}
			switch x := ins.(type) {
			case *ssa.Phi:
				if scalar(x.Type()) {
					c.variable(x)
					continue
				}
			case *ssa.Extract:
				if _, ok := x.Tuple.(*ssa.Call); ok && scalar(x.Type()) {
					c.variable(x)
					continue
				}
			case *ssa.UnOp:
				if scalar(x.X.Type()) && (x.Op == token.NOT || x.Op == token.SUB || x.Op == token.XOR) {
					c.variable(x)
					continue
				}
			case *ssa.DebugRef, *ssa.If, *ssa.Jump, *ssa.Return:
				continue
			case *ssa.BinOp:
				if scalar(x.X.Type()) && scalar(x.Y.Type()) {
					switch x.Op {
					case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT, token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
						c.variable(x)
						continue
					case token.SHL, token.SHR:
						if call, ok := x.Y.(*ssa.Call); ok && c.isChoice(call) {
							c.variable(x)
							continue
						}
					}
				}
			case *ssa.MakeInterface:
				if _, ok := literal(x.X); ok && types.Identical(x.X.Type(), types.Typ[types.String]) {
					continue
				}
			case *ssa.Panic:
				if _, ok := x.X.(*ssa.MakeInterface); ok {
					continue
				}
			case *ssa.Call:
				if err := c.call(fn, x); err != nil {
					return err
				}
				continue
			}
			return at(fn, ins.Pos(), fmt.Sprintf("unsupported typed instruction %T", ins))
		}
	}
	return nil
}

func (c *compiler) isChoice(x *ssa.Call) bool {
	fn := x.Call.StaticCallee()
	return fn != nil && fn.Object() == c.choose
}

func (c *compiler) call(fn *ssa.Function, x *ssa.Call) error {
	target := x.Call.StaticCallee()
	args := x.Call.Args
	if _, ok := c.failures[x]; ok {
		return nil
	}
	if target == nil || target == c.functions[0] {
		return at(fn, x.Pos(), "need a direct helper call")
	}
	if (target.Object() == c.step || target.Object() == c.choose) && (len(fn.Params) == 0 || args[0] != fn.Params[0]) {
		return at(fn, x.Pos(), "need a direct call with the current actor")
	}
	pc := len(c.pc) + 1
	c.pc[x] = pc
	if target.Object() == c.step || target.Object() == c.choose {
		label, ok := literal(args[1])
		if !ok {
			return at(fn, x.Pos(), "need a constant label")
		}
		count := 1
		if target.Object() == c.choose {
			n, ok := args[2].(*ssa.Const)
			if !ok {
				return at(fn, x.Pos(), "need a constant choice count")
			}
			v, ok := constant.Int64Val(n.Value)
			if !ok || v <= 0 || int64(int(v)) != v {
				return at(fn, x.Pos(), "need a positive choice count")
			}
			count = int(v)
		}
		c.offers = append(c.offers, offer{pc, label, count})
	} else {
		pkg := target.Pkg
		if origin := target.Origin(); origin != nil {
			pkg = origin.Pkg
		}
		if pkg != c.functions[0].Pkg || target.Signature.Recv() != nil || len(target.FreeVars) != 0 || target.Signature.Variadic() {
			return at(fn, x.Pos(), "need a non-variadic package helper")
		}
		for r := range target.Signature.Results().Variables() {
			if !scalar(r.Type()) {
				return at(fn, x.Pos(), "need scalar helper results")
			}
		}
		for i, p := range target.Params {
			if i == 0 && len(fn.Params) > 0 && args[0] == fn.Params[0] && types.Identical(p.Type(), c.functions[0].Params[0].Type()) {
				continue
			}
			if !scalar(p.Type()) {
				return at(fn, x.Pos(), "need scalar helper arguments")
			}
		}
		if !slices.Contains(c.functions, target) {
			c.functions = append(c.functions, target)
		}
		c.calls[target] = append(c.calls[target], x)
	}
	if scalar(x.Type()) {
		c.variable(x)
	}
	return nil
}
