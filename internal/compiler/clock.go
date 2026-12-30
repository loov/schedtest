package compiler

import (
	"fmt"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

func timeFunction(call *ssa.Call, name string) bool {
	fn, ok := call.Call.Value.(*ssa.Function)
	return ok && fn.Pkg != nil && fn.Pkg.Pkg.Path() == "time" && fn.Object() != nil && fn.Pkg.Pkg.Scope().Lookup(name) == fn.Object()
}

func timerConstructor(call *ssa.Call) bool {
	return timeFunction(call, "NewTimer") || timeFunction(call, "NewTicker")
}

func timerField(x *ssa.FieldAddr) *ssa.Call {
	call, ok := x.X.(*ssa.Call)
	if !ok || !timerConstructor(call) {
		return nil
	}
	_, index, _ := types.LookupFieldOrMethod(call.Type(), false, nil, "C")
	if len(index) != 1 || index[0] != x.Field {
		return nil
	}
	return call
}

func timerLoad(x *ssa.UnOp) *ssa.Call {
	addr, ok := x.X.(*ssa.FieldAddr)
	if !ok || x.Op != token.MUL {
		return nil
	}
	return timerField(addr)
}

func timerSource(v ssa.Value) *ssa.Call {
	switch x := v.(type) {
	case *ssa.Call:
		if timeFunction(x, "After") {
			return x
		}
	case *ssa.UnOp:
		return timerLoad(x)
	}
	return nil
}

func afterCall(x *ssa.UnOp) *ssa.Call {
	if x.Op != token.ARROW || x.CommaOk {
		return nil
	}
	return timerSource(x.X)
}

type timerChange struct {
	reset ssa.Value
	gap   bool
}

func checkTimerChannel(v ssa.Value) {
	for _, use := range *v.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.UnOp:
			if afterCall(x) != nil {
				continue
			}
		case *ssa.Call:
			if timerBuiltin(x) {
				continue
			}
		}
		fail(use.Parent(), use, "timer channel needs local receives, len or cap")
	}
}

// A Timer handle and C must keep the original binding. Check the
// complete use lists before eliding the handle and field address.
func checkTimerHandle(v *ssa.Call) {
	for _, use := range *v.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.Call:
			if timerReceiver(x) != nil {
				continue
			}
		case *ssa.FieldAddr:
			if timerField(x) != nil {
				for _, read := range *x.Referrers() {
					if _, debug := read.(*ssa.DebugRef); debug {
						continue
					}
					load, ok := read.(*ssa.UnOp)
					if !ok || timerLoad(load) == nil {
						fail(read.Parent(), read, "timer channel reassigned or aliased")
					}
					checkTimerChannel(load)
				}
				continue
			}
		}
		fail(use.Parent(), use, "need a local timer with direct Stop, Reset or C")
	}
}

// Each actor in a group owns one slot per expanded timer creation.
// A pending deadline can advance time even after the channel dies.
// Once due, the deadline is the timestamp waiting in the channel.
type channelTimer struct {
	start     *ssa.Call
	base      int
	immediate bool
	ticker    bool
}

func (tm *channelTimer) slot(id string) string {
	return fmt.Sprintf("s.Clock.Timers[%s+(%d)]", id, tm.base)
}

func (tm *channelTimer) period(id string) string {
	return fmt.Sprintf("s.Clock.Periods[%s+(%d)]", id, tm.base)
}

func checkInterval(at *ssa.Call, v ssa.Value) {
	if c, ok := v.(*ssa.Const); ok {
		if n, ok := integerValue(c); ok && n > 0 {
			return
		}
	}
	fail(at.Parent(), at, "ticker needs a positive constant interval")
}

func timerBuiltin(x *ssa.Call) bool {
	if builtin(x) != "len" && builtin(x) != "cap" {
		return false
	}
	return timerSource(x.Call.Args[0]) != nil
}

func timerReceiver(x *ssa.Call) *ssa.Call {
	if len(x.Call.Args) == 0 {
		return nil
	}
	recv, ok := x.Call.Args[0].(*ssa.Call)
	if ok && timerConstructor(recv) && (method(x, recv, "Stop") || method(x, recv, "Reset")) {
		return recv
	}
	return nil
}

func (p *expansion) timerCall(x *ssa.Call) bool {
	handle := timerConstructor(x)
	if handle || timeFunction(x, "After") {
		if p.end == 0 || p.e.lanes != nil || p.shared != nil {
			fail(p.fn, x, "timer needs a fixed actor with local registers")
		}
		if handle {
			checkTimerHandle(x)
		} else {
			checkTimerChannel(x)
		}
		if p.timer == nil {
			p.timer = map[ssa.Instruction]*channelTimer{}
		}
		p.e.clock = true
		tm := &channelTimer{start: x, base: p.e.timerSlots - p.first}
		if timeFunction(x, "NewTicker") {
			checkInterval(x, x.Call.Args[0])
			tm.ticker = true
			p.e.tickers = true
		}
		p.e.timerSlots += p.end - p.first
		p.timer[x] = tm
		p.code = append(p.code, x)
		return true
	}
	if timerBuiltin(x) {
		if tm := p.timer[timerSource(x.Call.Args[0])]; tm != nil {
			p.timer[x] = tm
			p.code = append(p.code, x)
			return true
		}
	}
	if recv := timerReceiver(x); recv != nil && p.timer[recv] != nil {
		if p.timerChanges == nil {
			p.timerChanges = map[ssa.Instruction]*timerChange{}
		}
		op := new(timerChange)
		if method(x, recv, "Reset") {
			op.reset = x.Call.Args[1]
			if p.timer[recv].ticker {
				checkInterval(x, op.reset)
			}
		}
		p.timerChanges[x] = op
		p.timer[x] = p.timer[recv]
		p.code = append(p.code, x)
		p.e.timerControls = true
		return true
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
	e.line("func @expireSSA(s *@worldSSA){")
	for _, b := range e.groups {
		for _, ins := range b.code {
			tm := b.timer[ins]
			if tm == nil || tm.start != ins {
				continue
			}
			e.line("for id:=%d;id<%d;id++ {", b.first, b.end)
			if !tm.ticker {
				e.line("if due:=%s;due==0||due>s.Clock.Now{continue}", tm.slot("id"))
			}
			e.line("switch s.%s.PC{", b.actorFrame())
			for _, g := range b.gates[1:] {
				if b.live[g.at][tm.start] {
					e.line("case %d: continue", g.pc)
				}
			}
			e.line("};%s=0", tm.slot("id"))
			if tm.ticker {
				e.line("%s=0", tm.period("id"))
			}
			e.line("}")
		}
	}
	e.line("}")
}

// Sleep parks at the call. A deadline makes the wake gate runnable,
// leaving the scheduler free to advance to a later deadline first.
func (p *expansion) sleep(call *ssa.Call, subst func(ssa.Value) ssa.Value) bool {
	if !timeFunction(call, "Sleep") {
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

func (e *emitter) emitTimer(tm *channelTimer, op *timerChange, x *ssa.Call, arg func(ssa.Value) string) {
	slot := tm.slot("c.Actor")
	if op != nil {
		if !tm.ticker {
			e.line("%s=%s!=0", arg(x), slot)
		}
		if op.reset == nil {
			e.line("%s=0", slot)
			if tm.ticker {
				e.line("%s=0", tm.period("c.Actor"))
			}
		} else {
			e.deadline(slot, arg(op.reset))
			if tm.ticker {
				e.line("%s=%s", tm.period("c.Actor"), arg(op.reset))
			}
		}
	} else if x == tm.start {
		d := arg(x.Call.Args[0])
		e.deadline(slot, d)
		if tm.ticker {
			e.line("%s=%s", tm.period("c.Actor"), d)
		}
	} else {
		e.line("%s=0", arg(x))
	}
}

// A ticker queues its first missed tick. After delivery, skip all
// later missed periods and resume at the next point on its phase.
func (e *emitter) receiveTimer(tm *channelTimer, dst string) {
	slot := tm.slot("c.Actor")
	e.line("%s=@st.ModelNow(%s)", dst, slot)
	if !tm.ticker {
		e.line("%s=0", slot)
		return
	}
	e.line("if s.Clock.Now==@st.LastClock{%s=0}else{", slot)
	e.line("period:=%s", tm.period("c.Actor"))
	e.deadline(slot, fmt.Sprintf("period-(s.Clock.Now-%s)%%period", slot))
	e.line("}")
}

func (e *emitter) deadline(slot, d string) {
	e.line("%s=s.Clock.Now+min(max(int64(0),%s),@st.LastClock-s.Clock.Now)", slot, d)
}

func (e *emitter) clockCode() {
	e.line("func @delaySSA(s *@worldSSA)@time.Duration{")
	if e.timerControls {
		e.line("if s.Clock.Stopping!=0{return 0}")
	}
	e.line(` var d int64
 for _,wake:=range s.Clock.Wake{
 if next:=wake-s.Clock.Now;next>0&&(d==0||next<d){d=next}
 }
 `)
	if e.tickers {
		// An unattended ticker never makes the clock advance.
		for _, b := range e.groups {
			for _, ins := range b.code {
				tm := b.timer[ins]
				if tm == nil || tm.start != ins {
					continue
				}
				e.line("for id:=%d;id<%d;id++{", b.first, b.end)
				if tm.ticker {
					e.line("switch s.%s.PC{", b.actorFrame())
					for _, g := range b.gates[1:] {
						if recv, ok := g.at.(*ssa.UnOp); ok && recv.Op == token.ARROW && b.timer[recv] == tm {
							e.line("case %d:", g.pc)
						}
					}
					e.line("default:continue}")
				}
				e.line("if next:=%s-s.Clock.Now;next>0&&(d==0||next<d){d=next}}", tm.slot("id"))
			}
		}
	} else if e.timerSlots > 0 {
		e.line("for _,due:=range s.Clock.Timers{if next:=due-s.Clock.Now;next>0&&(d==0||next<d){d=next}}")
	}
	e.line("return @time.Duration(d)}")
	if e.timerSlots > 0 {
		e.expireTimers()
	}
}

// Resolve the declared time operation before lowering. A method
// promoted by a wrapper must go through its original receiver first.
type ClockOp uint8

const (
	noClockOp ClockOp = iota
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

func ClockOperation(call *ssa.Call) ClockOp {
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
		op   ClockOp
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

// observesClock determines whether a clock operation counts as an act
// before unlocking, changing a timer or notifying a condition. Local
// arithmetic on time values and len or cap of timer channels are quiet.
func (b *body) observesClock(ins ssa.Instruction) bool {
	if tm := b.timer[ins]; tm != nil {
		u, ok := ins.(*ssa.UnOp)
		return ins == tm.start || b.timerChanges[ins] != nil || ok && u.Op == token.ARROW
	}
	if call, ok := ins.(*ssa.Call); ok {
		return b.clockOps[call].ReadsClock()
	}
	return false
}

func (op ClockOp) ReadsClock() bool { return op == nowOp || op == sinceOp || op == untilOp }
func (op ClockOp) IsNow() bool      { return op == nowOp }
func (op ClockOp) CanFail() bool    { return op == addOp }

func (e *emitter) emitClockCall(b *body, call *ssa.Call, op ClockOp, arg func(ssa.Value) string) {
	now := pattern("@st.ModelNow(1)")
	if e.clock {
		now = pattern("@st.ModelNow(s.Clock.Now)")
	}
	op.Emit(e.line, call, arg, now, func() {
		if b.end != 0 {
			e.line("s.TimeLimit=true;*f=@frame%sSSA{PC:-1};return", b.suffix)
		} else if b.predicate {
			e.line("panic(%s)", timeLimit)
		} else {
			e.line("return %s", timeLimit)
		}
	})
}

// Emit lowers a resolved time operation. The caller supplies the current
// instant and the exit to take if an addition exceeds the model range.
func (op ClockOp) Emit(line func(string, ...any), call *ssa.Call, arg func(ssa.Value) string, now string, limit func()) {
	dst := arg(call)
	args := call.Call.Args
	if op == nowOp {
		line("%s=%s", dst, now)
		return
	}
	v := arg(args[0])
	switch op {
	case sinceOp:
		line("%s=%s.Sub(%s)", dst, now, v)
	case untilOp:
		line("%s=%s.Sub(%s)", dst, v, now)
	case beforeOp, afterOp, equalOp, compareOp, subOp:
		line("%s=%s.%s(%s)", dst, v, call.Call.StaticCallee().Name(), arg(args[1]))
	case zeroOp:
		line("%s=%s.IsZero()", dst, v)
	case nanoOp, microOp, milliOp:
		div := [...]int{1, 1000, 1000000}[op-nanoOp]
		line("%s=int64(%s)/%d", dst, v, div)
	case addOp:
		line("if sum,ok:=%s.Add(%s);ok{%s=sum}else{", v, arg(args[1]), dst)
		limit()
		line("}")
	default:
		panic("unresolved clock operation")
	}
}

var timeLimit = pattern(`@st.Limitation("time.Time.Add leaves the years the model can represent")`)

func IsTime(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	pkg := n.Obj().Pkg()
	return pkg != nil && pkg.Path() == "time" && pkg.Scope().Lookup("Time") == n.Obj()
}

// TimerSource resolves direct operations on a locally constructed timer.
// A zero result leaves the instruction to the ordinary lowering rules.
func TimerSource(ins ssa.Instruction) (start *ssa.Call, ticker bool) {
	switch x := ins.(type) {
	case *ssa.Call:
		switch {
		case timerConstructor(x), timeFunction(x, "After"):
			start = x
		case timerBuiltin(x):
			start = timerSource(x.Call.Args[0])
		default:
			start = timerReceiver(x)
		}
	case *ssa.FieldAddr:
		start = timerField(x)
	case *ssa.UnOp:
		if x.Op == token.ARROW {
			start = afterCall(x)
		} else {
			start = timerLoad(x)
		}
	}
	return start, start != nil && timeFunction(start, "NewTicker")
}
