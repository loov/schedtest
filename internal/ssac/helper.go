package ssac

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Expand straight-line calls before choosing program counters. Each call
// gets distinct registers, even when two closures use the same method
// with different receivers. Leave the program and its use lists intact.
type expansion struct {
	*body
	e           *emitter
	depth, work int
	block       *ssa.BasicBlock
	tuples      map[*ssa.Call][]ssa.Value
}

func (e *emitter) expand(b *body) {
	b.elided = make(map[*ssa.BasicBlock]int)
	b.instrs = make(map[*ssa.BasicBlock][]ssa.Instruction)
	b.results = make(map[ssa.Value]ssa.Value)
	b.localDefers = make(map[*ssa.RunDefers]int)
	p := expansion{body: b, e: e, tuples: map[*ssa.Call][]ssa.Value{}}
	for _, block := range b.blocks {
		p.block = block
		start := len(b.code)
		for _, ins := range block.Instrs {
			p.emit(ins)
		}
		b.instrs[block] = b.code[start:len(b.code):len(b.code)]
	}
}

func (p *expansion) emit(ins ssa.Instruction) {
	switch x := ins.(type) {
	case *ssa.DebugRef:
		return
	case *ssa.FieldAddr:
		if p.records.bind(x, p.captures) {
			p.elided[p.block]++
			return
		}
		if p.depth > 0 {
			fail(p.fn, x, "dynamic field in helper")
		}
	case *ssa.Extract:
		if call, ok := x.Tuple.(*ssa.Call); ok && p.tuples[call] != nil {
			p.results[x] = p.tuples[call][x.Index]
		} else if p.depth > 0 {
			fail(p.fn, x, "unsupported helper tuple")
		}
	case *ssa.Call:
		if fn, ok := x.Call.Value.(*ssa.Function); ok && p.helper(x, fn) {
			p.inline(x, fn)
			return
		}
		if p.depth > 0 && !p.e.leaf(x.Call.StaticCallee()) {
			v := p.receiver(x)
			if v == nil || !(method(x, v, "Lock") || method(x, v, "Unlock") || method(x, v, "Step") || method(x, v, "Choose") || method(x, v, "Index")) {
				fail(p.fn, x, "unsupported helper call")
			}
		}
	case *ssa.Phi:
		if _, ptr := x.Type().(*types.Pointer); ptr {
			p.e.edges = true
		}
	}
	for _, operand := range ins.Operands(nil) {
		if p.records[*operand] != nil {
			fail(p.fn, ins, "unsupported use of shared struct")
		}
	}
	p.code = append(p.code, ins)
}

func (p *expansion) receiver(call *ssa.Call) ssa.Value {
	if len(call.Call.Args) == 0 {
		return nil
	}
	v := call.Call.Args[0]
	if p.end != 0 && v == p.fn.Params[0] {
		return v
	}
	if id, ok := p.captures[v]; ok && p.e.mutexes[id] {
		return v
	}
	return nil
}

// Keep pure arithmetic leaves as ordinary functions. For other calls,
// specialize only on known addresses and the actor's own parameter.
func (p *expansion) helper(call *ssa.Call, fn *ssa.Function) bool {
	decl := fn
	if origin := fn.Origin(); origin != nil {
		decl = origin
	}
	if decl.Pkg != p.e.root.Pkg || fn.Parent() != nil || len(fn.FreeVars) != 0 || len(fn.Params) != len(call.Call.Args) {
		return false
	}
	bound := false
	for _, arg := range call.Call.Args {
		if scalar(arg.Type()) {
			continue
		}
		id, ok := p.captures[arg]
		if p.records[arg] == nil && !(ok && (scalar(p.e.types[id]) || p.e.mutexes[id])) && !(p.end != 0 && arg == p.fn.Params[0]) {
			return false
		}
		bound = true
	}
	return bound
}

func (p *expansion) inline(call *ssa.Call, fn *ssa.Function) {
	if len(fn.Blocks) != 1 && !(len(fn.Blocks) == 2 && fn.Blocks[1] == fn.Recover && emptyRecovery(fn)) {
		fail(p.fn, call, "need a straight-line helper")
	}
	body := fn.Blocks[0].Instrs
	ret, ok := body[len(body)-1].(*ssa.Return)
	if !ok {
		fail(p.fn, call, "need a returning helper")
	}
	for _, v := range ret.Results {
		if !scalar(v.Type()) {
			fail(p.fn, call, "need scalar helper results")
		}
	}
	p.work += len(body)
	if p.depth >= 32 || p.work > 1<<16 {
		fail(p.fn, call, "helper expansion exceeds budget")
	}
	p.depth++
	args := map[ssa.Value]ssa.Value{}
	for i, param := range fn.Params {
		args[param] = call.Call.Args[i]
	}
	subst := func(v ssa.Value) ssa.Value {
		if v == nil {
			return nil
		}
		switch v.(type) {
		case *ssa.Function, *ssa.Const:
			return v
		}
		if arg := args[v]; arg != nil {
			return arg
		}
		fail(fn, call, "unbound helper operand")
		return nil
	}
	pending := 0
	for _, ins := range body[:len(body)-1] {
		var copyIns ssa.Instruction
		switch x := ins.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.Extract:
			c := *x
			copyIns = &c
		case *ssa.FieldAddr:
			c := *x
			copyIns = &c
		case *ssa.UnOp:
			if !scalar(x.Type()) || x.Op == token.ARROW {
				fail(fn, x, "unsupported helper load")
			}
			c := *x
			copyIns = &c
		case *ssa.BinOp:
			if !scalar(x.X.Type()) || !scalar(x.Y.Type()) {
				fail(fn, x, "non-scalar helper arithmetic")
			}
			switch x.Op {
			case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT, token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			default:
				fail(fn, x, "unsupported helper arithmetic")
			}
			c := *x
			copyIns = &c
		case *ssa.Convert:
			if !wordType(x.X.Type()) || !wordType(x.Type()) {
				fail(fn, x, "unsupported helper conversion")
			}
			c := *x
			copyIns = &c
		case *ssa.Store:
			if !scalar(x.Val.Type()) {
				fail(fn, x, "non-scalar helper store")
			}
			c := *x
			copyIns = &c
		case *ssa.Call:
			c := *x
			c.Call.Args = slices.Clone(x.Call.Args)
			copyIns = &c
		case *ssa.Defer:
			c := *x
			c.Call.Args = slices.Clone(x.Call.Args)
			copyIns = &c
			pending++
		case *ssa.RunDefers:
			c := *x
			copyIns = &c
			p.localDefers[&c] = pending
			pending = 0
		default:
			fail(fn, ins, "unsupported helper instruction")
		}
		for _, operand := range copyIns.Operands(nil) {
			*operand = subst(*operand)
		}
		if v, ok := ins.(ssa.Value); ok {
			args[v] = copyIns.(ssa.Value)
		}
		p.emit(copyIns)
	}
	if pending != 0 {
		fail(fn, ret, "unrun helper defers")
	}
	p.depth--
	// Keep charging returns and removed calls against the loop budget.
	p.elided[p.block] += 2
	switch len(ret.Results) {
	case 0:
	case 1:
		p.elided[p.block]--
		// Keep the original result identity as a scalar assignment.
		p.results[call] = subst(ret.Results[0])
		p.code = append(p.code, call)
	default:
		// Each Extract takes its value from this invocation. The
		// tuple itself needs no storage, even across a suspension.
		for _, v := range ret.Results {
			p.tuples[call] = append(p.tuples[call], subst(v))
		}
	}
}
