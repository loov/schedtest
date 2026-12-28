package ssac

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Only fuse the timer with a single, adjacent receive. Other uses
// need an independent channel whose lifetime can span several gates.
func isAfter(call *ssa.Call) bool {
	fn, ok := call.Call.Value.(*ssa.Function)
	return ok && fn.Pkg != nil && fn.Pkg.Pkg.Path() == "time" && fn.Object() != nil && fn.Pkg.Pkg.Scope().Lookup("After") == fn.Object()
}

func (p *expansion) after(call *ssa.Call) {
	recv, ok := onlyUser(call).(*ssa.UnOp)
	if p.end == 0 || p.e.lanes != nil || !ok || recv.Op != token.ARROW || recv.CommaOk || recv.Block() != call.Block() {
		fail(p.fn, call, "time.After needs an immediate receive in a fixed actor")
	}
	code := call.Block().Instrs
	for _, ins := range code[slices.Index(code, ssa.Instruction(call))+1:] {
		if ins == recv {
			break
		}
		if _, debug := ins.(*ssa.DebugRef); !debug {
			fail(p.fn, call, "time.After needs an immediate receive")
		}
	}
	p.elided[p.block]++
	p.e.clock = true
}

func afterCall(x *ssa.UnOp) *ssa.Call {
	call, ok := x.X.(*ssa.Call)
	if !ok || x.Op != token.ARROW || x.CommaOk || !isAfter(call) {
		return nil
	}
	return call
}

func (p *expansion) delivery(x *ssa.UnOp, subst func(ssa.Value) ssa.Value) *ssa.UnOp {
	call := afterCall(x)
	if call == nil || p.e.controlled(call) {
		return nil
	}
	d := call.Call.Args[0]
	if subst != nil {
		copy := *x
		x = &copy
		d = subst(d)
	}
	if p.afterWait == nil {
		p.afterWait = map[ssa.Instruction]ssa.Value{}
	}
	p.afterWait[x] = d
	p.code = append(p.code, x)
	return x
}

// Sleep parks at the call. A deadline makes the wake gate runnable,
// leaving the scheduler free to advance to a later deadline first.
func (p *expansion) sleep(call *ssa.Call, subst func(ssa.Value) ssa.Value) bool {
	fn, ok := call.Call.Value.(*ssa.Function)
	if !ok || fn.Pkg == nil || fn.Pkg.Pkg.Path() != "time" || fn.Object() == nil || fn.Pkg.Pkg.Scope().Lookup("Sleep") != fn.Object() {
		return false
	}
	if p.end == 0 || p.e.lanes != nil {
		fail(p.fn, call, "time.Sleep needs a fixed actor")
	}
	d := call.Call.Args[0]
	if subst != nil {
		d = subst(d)
	}
	p.e.clock = true
	if c, ok := d.(*ssa.Const); ok {
		n, valid := integerValue(c)
		if !valid {
			fail(p.fn, call, "invalid sleep duration")
		}
		if n <= 0 {
			p.elided[p.block]++
			return true
		}
	}
	p.code = append(p.code, &callControl{Instruction: call, sleep: d})
	return true
}

func (e *emitter) parkSleep(d string) {
	e.line("if %s>st.SSALastClock-s.Clock.Now{s.Clock.Wake[c.Actor]=st.SSALastClock}else{s.Clock.Wake[c.Actor]=s.Clock.Now+%s}", d, d)
}

func (e *emitter) clockCode() {
	e.line(`func delaySSA(s *worldSSA)time.Duration{
 var d int64
 for _,wake:=range s.Clock.Wake{
 if next:=wake-s.Clock.Now;next>0&&(d==0||next<d){d=next}
 }
 return time.Duration(d)
 }`)
}

// Resolve the declared time operation before lowering. A method
// promoted by a wrapper must go through its original receiver first.
type clockOp uint8

const (
	noClockOp clockOp = iota
	nowOp
	sinceOp
	untilOp
	beforeOp
	afterOp
	equalOp
	compareOp
	zeroOp
	subOp
	addOp
	nanoOp
	microOp
	milliOp
)

func clockOperation(call *ssa.Call) clockOp {
	fn, ok := call.Call.Value.(*ssa.Function)
	if !ok || fn.Pkg == nil || fn.Pkg.Pkg.Path() != "time" || fn.Object() == nil {
		return noClockOp
	}
	scope := fn.Pkg.Pkg.Scope()
	switch fn.Object() {
	case scope.Lookup("Now"):
		return nowOp
	case scope.Lookup("Since"):
		return sinceOp
	case scope.Lookup("Until"):
		return untilOp
	}
	if len(call.Call.Args) == 0 {
		return noClockOp
	}
	v := call.Call.Args[0]
	t, ok := types.Unalias(v.Type()).(*types.Named)
	if !ok {
		return noClockOp
	}
	type binding struct {
		name string
		op   clockOp
	}
	var methods []binding
	switch t.Obj() {
	case scope.Lookup("Time"):
		methods = []binding{
			{"Before", beforeOp}, {"After", afterOp}, {"Equal", equalOp}, {"Compare", compareOp},
			{"IsZero", zeroOp}, {"Sub", subOp}, {"Add", addOp},
		}
	case scope.Lookup("Duration"):
		methods = []binding{{"Nanoseconds", nanoOp}, {"Microseconds", microOp}, {"Milliseconds", milliOp}}
	}
	for _, m := range methods {
		if method(call, v, m.name) {
			return m.op
		}
	}
	return noClockOp
}

func (e *emitter) emitClockCall(b *body, call *ssa.Call, op clockOp, arg func(ssa.Value) string) {
	dst := arg(call)
	now := "st.SSANow(1)"
	if e.clock {
		now = "st.SSANow(s.Clock.Now)"
	}
	args := call.Call.Args
	if op == nowOp {
		e.line("%s=%s", dst, now)
		return
	}
	v := arg(args[0])
	switch op {
	case sinceOp:
		e.line("%s=%s.Sub(%s)", dst, now, v)
	case untilOp:
		e.line("%s=%s.Sub(%s)", dst, v, now)
	case beforeOp, afterOp, equalOp, compareOp, subOp:
		e.line("%s=%s.%s(%s)", dst, v, call.Call.StaticCallee().Name(), arg(args[1]))
	case zeroOp:
		e.line("%s=%s.IsZero()", dst, v)
	case nanoOp, microOp, milliOp:
		div := [...]int{1, 1000, 1000000}[op-nanoOp]
		e.line("%s=int64(%s)/%d", dst, v, div)
	case addOp:
		e.line("if sum,ok:=%s.Add(%s);ok{%s=sum}else{", v, arg(args[1]), dst)
		if b.end != 0 {
			e.line("s.TimeLimit=true;*f=frame%sSSA{PC:-1};return", b.suffix)
		} else if b.predicate {
			e.line("panic(%s)", timeLimit)
		} else {
			e.line("return %s", timeLimit)
		}
		e.line("}")
	default:
		fail(b.fn, call, "unsupported clock operation")
	}
}

const timeLimit = `st.Limitation("time.Time.Add leaves the years the model can represent")`

func isTime(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	pkg := n.Obj().Pkg()
	return pkg != nil && pkg.Path() == "time" && pkg.Scope().Lookup("Time") == n.Obj()
}
