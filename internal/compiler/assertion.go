package compiler

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

type assertion struct {
	format *ssa.Const
	args   []ssa.Value
}

// Identify actor operations that do not introduce a scheduling point.
// Keep the original argument values, including ones evaluated before a
// scheduling point. No interface or slice belongs in the saved frame.
func (e *emitter) planActorCalls(b *body) {
	if b.end == 0 || len(b.fn.Params) != 1 {
		return
	}
	for _, ins := range b.code {
		call, ok := ins.(*ssa.Call)
		if !ok {
			continue
		}
		if b.assertions[call] != nil || e.planFormat(e.root.Pkg.Pkg, b, call) {
			continue
		}
		switch {
		case b.actorMethod(call, "Index"):
			if b.index == nil {
				b.index = map[ssa.Value]bool{}
			}
			b.index[call] = true
			continue
		case b.actorMethod(call, "Fatal"), b.actorMethod(call, "Fatalf"):
			e.bindAssertion(b, call, e.assertionArgs(b, call))
			if e.sharedMemory {
				b.assertionMemory(call)
			}
		}
	}
}

func (e *emitter) assertionArgs(b *body, call *ssa.Call) *assertion {
	a := new(assertion)
	if method(call, call.Call.Args[0], "Fatalf") {
		format, ok := call.Call.Args[1].(*ssa.Const)
		if !ok || !SimpleFormat(constant.StringVal(format.Value)) {
			fail(b.fn, call, "need a bounded constant assertion format")
		}
		a.format = format
	}
	a.args, _ = e.formatArgs(e.root.Pkg.Pkg, b, call, false)
	return a
}

func (e *emitter) bindAssertion(b *body, call *ssa.Call, a *assertion) {
	if b.assertions == nil {
		b.assertions = map[ssa.Instruction]*assertion{}
	}
	b.assertions[call] = a
	e.assertions = true
	e.printf = true
}

// Inspect the original use lists before the helper's instructions are
// cloned. Only the variadic backing and boxes disappear. Each call
// still evaluates the operands in place, including intervening pauses.
func (p *expansion) helperLiterals(g *invocation, args map[ssa.Value]ssa.Value) (map[*ssa.Call]*assertion, map[ssa.Instruction]bool) {
	omit := p.choiceLiterals(g.blocks)
	var calls map[*ssa.Call]*assertion
	for _, block := range g.blocks {
		for _, ins := range block.Instrs {
			call, ok := ins.(*ssa.Call)
			if !ok || len(call.Call.Args) == 0 {
				continue
			}
			v := call.Call.Args[0]
			if !p.actors[args[v]] || !method(call, v, "Fatal") && !method(call, v, "Fatalf") {
				continue
			}
			if omit == nil {
				omit = make(map[ssa.Instruction]bool)
			}
			if calls == nil {
				calls = make(map[*ssa.Call]*assertion)
			}
			calls[call] = p.e.assertionArgs(&body{fn: call.Parent(), omit: omit}, call)
		}
	}
	return calls, omit
}

// SimpleFormat excludes dynamic widths, repeated indices and large fields.
// The model caps the output of fmt separately from ordinary strings.
func SimpleFormat(format string) bool {
	if len(format) > 1<<16 {
		return false
	}
	for {
		_, tail, ok := strings.Cut(format, "%")
		if !ok {
			return true
		}
		if len(tail) == 0 || !strings.ContainsRune("%vTtbcdoOqxXUs", rune(tail[0])) {
			return false
		}
		format = tail[1:]
	}
}

func (b *body) privateArgs(operand ssa.Value, use ssa.Instruction, call *ssa.Call) []*ssa.Store {
	if c, ok := operand.(*ssa.Const); ok && c.IsNil() {
		return nil
	}
	view, stores := LiteralArgs(operand, use)
	if view == nil {
		fail(call.Parent(), call, "need private formatting arguments")
	}
	OmitLiteral(view, stores, b.omit)
	return stores
}

// LiteralArgs recovers a full slice with a private backing and one consuming
// instruction. Leave it intact until the caller has also checked
// the stored values and decided to omit the literal.
func LiteralArgs(operand ssa.Value, use ssa.Instruction) (*ssa.Slice, []*ssa.Store) {
	view, ok := operand.(*ssa.Slice)
	if !ok || view.Low != nil || view.High != nil || view.Max != nil || onlyUser(view) != use {
		return nil, nil
	}
	alloc, ok := view.X.(*ssa.Alloc)
	if !ok {
		return nil, nil
	}
	array, ok := alloc.Type().(*types.Pointer).Elem().(*types.Array)
	if !ok || array.Len() > 256 {
		return nil, nil
	}
	args := make([]*ssa.Store, array.Len())
	// Every element must have exactly one store that dominates the
	// call. No other access to the array or its elements is allowed.
	for _, ref := range *alloc.Referrers() {
		if _, debug := ref.(*ssa.DebugRef); debug || ref == view {
			continue
		}
		addr, ok := ref.(*ssa.IndexAddr)
		if !ok {
			return nil, nil
		}
		i, ok := staticIndex(addr.Index)
		if !ok || i >= len(args) || args[i] != nil {
			return nil, nil
		}
		store, ok := onlyUser(addr).(*ssa.Store)
		if !ok || store.Addr != addr || !before(store, use) {
			return nil, nil
		}
		args[i] = store
	}
	for _, v := range args {
		if v == nil {
			return nil, nil
		}
	}
	return view, args
}

// OmitLiteral marks the private storage of a validated argument list.
func OmitLiteral(view *ssa.Slice, stores []*ssa.Store, omit map[ssa.Instruction]bool) {
	omit[view.X.(*ssa.Alloc)], omit[view] = true, true
	for _, store := range stores {
		omit[store.Addr.(*ssa.IndexAddr)], omit[store] = true, true
	}
}

func before(x, y ssa.Instruction) bool {
	if x.Block() != y.Block() {
		return x.Block().Dominates(y.Block())
	}
	ins := x.Block().Instrs
	return slices.Index(ins, x) < slices.Index(ins, y)
}

func onlyUser(v ssa.Value) ssa.Instruction {
	var found ssa.Instruction
	for _, ref := range *v.Referrers() {
		if _, debug := ref.(*ssa.DebugRef); debug {
			continue
		}
		if found != nil {
			return nil
		}
		found = ref
	}
	return found
}

// AssertionPrefix qualifies the assertion payload in a compiled failure.
// Native replay has the same payload without the source location.
func AssertionPrefix(fn *ssa.Function, at token.Pos) string {
	return fmt.Sprintf("%s %s: ", site(fn, at), fn.Name())
}

func (e *emitter) emitAssertion(b *body, call *ssa.Call, a *assertion, arg func(ssa.Value) string) {
	prefix := AssertionPrefix(call.Parent(), call.Pos())
	var args []string
	for _, v := range a.args {
		// Recreate the basic value boxed by the model.
		args = append(args, fmt.Sprintf("%s(%s)", v.Type().Underlying(), arg(v)))
	}
	if a.format != nil {
		e.line("s.Failure=@st.Violation(%q+@fmt.Sprintf(%s,[]any{%s}...))", prefix, arg(a.format), strings.Join(args, ","))
	} else {
		e.line("s.Failure=@st.Violation(%q+@fmt.Sprintln(%s));s.Failure=s.Failure[:len(s.Failure)-1]", prefix, strings.Join(args, ","))
	}
	e.stopOnFailure(b)
}

func (e *emitter) stopOnFailure(b *body) {
	// SSA still has a successor after the call. Keep its label
	// reachable to the Go compiler, even on an unconditional failure.
	e.line("if s.Failure!=\"\"{*f=@frame%sSSA{PC:-1};return}", b.suffix)
}

// A concrete operand with a single boxing use needs no saved interface.
// Skip only the compiler trap proved unreachable by checkSelect. Other
// synthetic panics (for instance range protocol checks) are unsupported.
func (e *emitter) planPanics(b *body) {
	for _, ins := range b.code {
		p, ok := ins.(*ssa.Panic)
		if !ok || b.impossible[p.Block()] {
			continue
		}
		if b.faults[p] != nil {
			continue
		}
		if b.end != 0 && IsNilPanic(p) {
			b.recordNilPanic(p)
			if change, ok := p.X.(*ssa.ChangeInterface); ok {
				b.omit[change] = true
			}
			continue
		}
		if b.panics[p] == nil {
			box := b.panicBox(p)
			b.recordPanic(p, box.X)
			b.omit[box] = true
		}
	}
}

func mayDivideByZero(op *ssa.BinOp) bool {
	if op.Op != token.QUO && op.Op != token.REM {
		return false
	}
	d, ok := op.Y.(*ssa.Const)
	return !ok || constant.Sign(d.Value) == 0
}

// Check the original use list before expanding a helper. Cloned
// instructions keep their source position but have no new use list.
func (b *body) panicBox(p *ssa.Panic) *ssa.MakeInterface {
	box, ok := p.X.(*ssa.MakeInterface)
	if b.end == 0 || !p.Pos().IsValid() || !ok || !panicScalar(box.X) || onlyUser(box) != p {
		fail(p.Parent(), p, "need a direct scalar actor panic")
	}
	return box
}

func panicScalar(v ssa.Value) bool {
	if scalar(v.Type()) {
		return true
	}
	// Constants need no named register or import. Only format the
	// underlying scalar when no user method can affect its text.
	_, literal := v.(*ssa.Const)
	n, named := types.Unalias(v.Type()).(*types.Named)
	return literal && named && n.NumMethods() == 0 && scalar(n.Underlying())
}

func (b *body) recordPanic(p *ssa.Panic, v ssa.Value) {
	if b.panics == nil {
		b.panics = map[ssa.Instruction]ssa.Value{}
	}
	b.panics[p] = v
}

func (e *emitter) emitPanic(b *body, p *ssa.Panic, arg func(ssa.Value) string) {
	v := b.panics[p]
	// Canonicalize byte and rune just as the model does for replay.
	typ := types.Typ[v.Type().Underlying().(*types.Basic).Kind()]
	prefix := fmt.Sprintf("%s %s: panic: ", site(p.Parent(), p.Pos()), p.Parent().Name())
	e.line("s.Panic=@st.NewModelPanic(%q+@fmt.Sprint(%s(%s)),%q)", prefix, typ, arg(v), e.panicType(v.Type()))
	e.line("*f=@frame%sSSA{PC:-1};return", b.suffix)
}
