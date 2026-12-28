package ssac

import (
	"fmt"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

func isAfter(call *ssa.Call) bool {
	fn, ok := call.Call.Value.(*ssa.Function)
	return ok && fn.Pkg != nil && fn.Pkg.Pkg.Path() == "time" && fn.Object() != nil && fn.Pkg.Pkg.Scope().Lookup("After") == fn.Object()
}

func afterCall(x *ssa.UnOp) *ssa.Call {
	call, ok := x.X.(*ssa.Call)
	if !ok || x.Op != token.ARROW || x.CommaOk || !isAfter(call) {
		return nil
	}
	return call
}

// Each actor in a group owns one slot per expanded timer creation.
// A pending deadline can advance time even after the channel dies.
// Once due, the deadline is the timestamp waiting in the channel.
type channelTimer struct {
	start     *ssa.Call
	base      int
	immediate bool
}

func (tm *channelTimer) slot(id string) string {
	return fmt.Sprintf("s.Clock.Timers[%s+(%d)]", id, tm.base)
}

func timerBuiltin(x *ssa.Call) bool {
	if builtin(x) != "len" && builtin(x) != "cap" {
		return false
	}
	ch, ok := x.Call.Args[0].(*ssa.Call)
	return ok && isAfter(ch)
}

func (p *expansion) timerCall(x *ssa.Call) bool {
	if isAfter(x) {
		if p.end == 0 || p.e.lanes != nil || p.shared != nil {
			fail(p.fn, x, "time.After needs a fixed actor with local registers")
		}
		for _, use := range *x.Referrers() {
			switch u := use.(type) {
			case *ssa.DebugRef:
				continue
			case *ssa.UnOp:
				if afterCall(u) != nil {
					continue
				}
			case *ssa.Call:
				if builtin(u) == "len" || builtin(u) == "cap" {
					continue
				}
			}
			fail(p.fn, use, "time.After needs local receives, len or cap")
		}
		if p.timer == nil {
			p.timer = map[ssa.Instruction]*channelTimer{}
		}
		p.e.clock = true
		tm := &channelTimer{start: x, base: p.e.timerSlots - p.first}
		p.e.timerSlots += p.end - p.first
		p.timer[x] = tm
		p.code = append(p.code, x)
		return true
	}
	if builtin(x) == "len" || builtin(x) == "cap" {
		if ch, ok := x.Call.Args[0].(*ssa.Call); ok && p.timer[ch] != nil && p.timer[ch].start == ch {
			p.timer[x] = p.timer[ch]
			p.code = append(p.code, x)
			return true
		}
	}
	return false
}

// A loop may reuse a slot only when the receive consumes its deadline
// before the next iteration can start.
func (p *expansion) timerReceive(x *ssa.UnOp) bool {
	tm := p.timer[afterCall(x)]
	if tm == nil {
		return false
	}
	tm.immediate = len(p.code) > 0 && p.code[len(p.code)-1] == tm.start && x.Block() == tm.start.Block() && onlyUser(tm.start) != nil
	p.timer[x] = tm
	p.code = append(p.code, x)
	return true
}

func (e *emitter) expireTimers() {
	e.line("func expireSSA(s *worldSSA){")
	for _, b := range e.groups {
		for _, ins := range b.code {
			tm := b.timer[ins]
			if tm == nil || tm.start != ins {
				continue
			}
			e.line("for id:=%d;id<%d;id++ {", b.first, b.end)
			e.line("if due:=%s;due>0&&due<=s.Clock.Now{", tm.slot("id"))
			e.line("switch s.%s.PC{", b.actorFrame())
			for _, g := range b.gates[1:] {
				if b.live[g.at][tm.start] {
					e.line("case %d: continue", g.pc)
				}
			}
			e.line("};%s=0}}", tm.slot("id"))
		}
	}
	e.line("}")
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

func (e *emitter) deadline(slot, d string) {
	e.line("%s=s.Clock.Now+min(max(int64(0),%s),st.SSALastClock-s.Clock.Now)", slot, d)
}

func (e *emitter) clockCode() {
	e.line(`func delaySSA(s *worldSSA)time.Duration{
 var d int64
 for _,wake:=range s.Clock.Wake{
 if next:=wake-s.Clock.Now;next>0&&(d==0||next<d){d=next}
 }
 `)
	if e.timerSlots > 0 {
		e.line("for _,due:=range s.Clock.Timers{if next:=due-s.Clock.Now;next>0&&(d==0||next<d){d=next}}")
	}
	e.line("return time.Duration(d)}")
	if e.timerSlots > 0 {
		e.expireTimers()
	}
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
