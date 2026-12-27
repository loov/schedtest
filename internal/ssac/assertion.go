package ssac

import (
	"fmt"
	"go/constant"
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
		var a assertion
		switch {
		case b.actorMethod(call, "Index"):
			if b.index == nil {
				b.index = map[ssa.Value]bool{}
			}
			b.index[call] = true
			continue
		case b.actorMethod(call, "Fatal"):
		case b.actorMethod(call, "Fatalf"):
			a.format, ok = call.Call.Args[1].(*ssa.Const)
			if !ok || !simpleFormat(constant.StringVal(a.format.Value)) {
				fail(b.fn, call, "need a bounded constant assertion format")
			}
		default:
			continue
		}
		if b.assertions == nil {
			b.assertions = map[ssa.Instruction]*assertion{}
		}
		a.args = b.assertionArgs(call)
		b.assertions[call] = &a
		e.assertions = true
	}
}

// Exclude dynamic widths, repeated operand indices and large fields.
// The model caps the output of fmt separately from ordinary strings.
func simpleFormat(format string) bool {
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

func (b *body) assertionArgs(call *ssa.Call) []ssa.Value {
	operand := call.Call.Args[len(call.Call.Args)-1]
	if c, ok := operand.(*ssa.Const); ok && c.IsNil() {
		return nil
	}
	reject := func() { fail(b.fn, call, "need private scalar assertion arguments") }
	view, ok := operand.(*ssa.Slice)
	if !ok || view.Low != nil || view.High != nil || view.Max != nil || onlyUser(view) != call {
		reject()
	}
	alloc, ok := view.X.(*ssa.Alloc)
	if !ok {
		reject()
	}
	array, ok := alloc.Type().(*types.Pointer).Elem().(*types.Array)
	if !ok || array.Len() > 256 {
		reject()
	}
	args := make([]ssa.Value, array.Len())
	// Every element must have exactly one store that dominates the
	// call. No other access to the array or its elements is allowed.
	b.omit[alloc], b.omit[view] = true, true
	text := 0
	for _, ref := range *alloc.Referrers() {
		if _, debug := ref.(*ssa.DebugRef); debug || ref == view {
			continue
		}
		addr, ok := ref.(*ssa.IndexAddr)
		if !ok {
			reject()
		}
		i, ok := staticIndex(addr.Index)
		if !ok || i >= len(args) || args[i] != nil {
			reject()
		}
		store, ok := onlyUser(addr).(*ssa.Store)
		if !ok || store.Addr != addr || !before(store, call) {
			reject()
		}
		box, ok := store.Val.(*ssa.MakeInterface)
		if !ok || !scalar(box.X.Type()) || onlyUser(box) != store {
			reject()
		}
		if box.X.Type().(*types.Basic).Info()&types.IsString != 0 {
			c, ok := box.X.(*ssa.Const)
			if !ok {
				reject()
			}
			text += len(constant.StringVal(c.Value))
			if text > 1<<20 {
				reject()
			}
		}
		args[i] = box.X
		b.omit[addr], b.omit[box], b.omit[store] = true, true, true
	}
	for _, v := range args {
		if v == nil {
			reject()
		}
	}
	return args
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

func (e *emitter) emitAssertion(b *body, call *ssa.Call, a *assertion, arg func(ssa.Value) string) {
	prefix := fmt.Sprintf("%s %s: ", site(b.fn, call.Pos()), b.fn.Name())
	var args []string
	for _, v := range a.args {
		// Preserve the concrete type when a constant becomes an interface.
		args = append(args, fmt.Sprintf("%s(%s)", v.Type(), arg(v)))
	}
	if a.format != nil {
		e.line("s.Failure=st.Violation(%q+fmt.Sprintf(%s,[]any{%s}...))", prefix, arg(a.format), strings.Join(args, ","))
	} else {
		e.line("s.Failure=st.Violation(%q+fmt.Sprintln(%s));s.Failure=s.Failure[:len(s.Failure)-1]", prefix, strings.Join(args, ","))
	}
	// SSA still has a successor after the call. Keep its label
	// reachable to the Go compiler, even on an unconditional failure.
	e.line("if s.Failure!=\"\"{*f=frame%sSSA{PC:-1};return}", b.suffix)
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
		if b.panics[p] == nil {
			box := b.panicBox(p)
			b.recordPanic(p, box.X)
			b.omit[box] = true
		}
		e.panics = true
	}
}

// Check the original use list before expanding a helper. Cloned
// instructions keep their source position but have no new use list.
func (b *body) panicBox(p *ssa.Panic) *ssa.MakeInterface {
	box, ok := p.X.(*ssa.MakeInterface)
	if b.end == 0 || !p.Pos().IsValid() || !ok || !scalar(box.X.Type()) || onlyUser(box) != p {
		fail(p.Parent(), p, "need a direct scalar actor panic")
	}
	return box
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
	typ := types.Typ[v.Type().(*types.Basic).Kind()]
	prefix := fmt.Sprintf("%s %s: panic: ", site(p.Parent(), p.Pos()), p.Parent().Name())
	e.line("s.Panic=st.NewStudyPanic(%q+fmt.Sprint(%s(%s)),%q)", prefix, typ, arg(v), typ.String())
	e.line("*f=frame%sSSA{PC:-1};return", b.suffix)
}
