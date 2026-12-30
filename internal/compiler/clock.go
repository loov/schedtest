package compiler

import (
	"go/token"
	"go/types"

	modelruntime "github.com/loov/schedtest/internal/runtime"
	"golang.org/x/tools/go/ssa"
)

func (c *compiler) sleeping(ins ssa.Instruction) bool {
	if !c.clock {
		return false
	}
	x, ok := ins.(*ssa.Call)
	_, controlled := c.controls[x]
	return ok && !controlled && c.callee(x) != nil && c.callee(x).Object() == c.sleep
}

// A positive duration becomes a deadline at the call. The scheduler
// may advance again before this actor actually runs.
func (c *compiler) emitSleep(x *ssa.Call, live []spill) {
	d := c.expr(x.Call.Args[0])
	c.line("if %s<=0{goto awake%d}", d, c.pc[x])
	c.line("s.wake=w.Now+min(int64(%s),%d-w.Now)", d, modelruntime.LastClock)
	c.saveDepth()
	c.save(live)
	c.line("s.pc=%d;return;resume%d:", c.pc[x], c.pc[x])
	c.restore(live)
	c.line("s.wake=0")
	if len(c.gaps) > 0 {
		c.line("acted=true")
	}
	c.line("awake%d:", c.pc[x])
}

func (c *compiler) bindClock(src *Source) {
	src.Line(`delay:=func(w *@worldSSA)@time.Duration{
	var d int64
	for i:=range w.Actors{`)
	c.timerDelay(src)
	src.Line(`if next:=w.Actors[i].wake-w.Now;next>0&&(d==0||next<d){d=next}
	}
	return @time.Duration(d)
	}
	observe.Delay=delay
	m.Delay=func(w @worldSSA)@time.Duration{return delay(&w)}
	m.ClockAccess=func(@worldSSA)@st.Access{return @st.Access{Unknown:true}}`)
}

// An instant is a comparable value, including when spilled into a
// recursive frame. Its physical fields also determine alignment.
func (c *compiler) instantType() *types.Named {
	if c.instant == nil {
		name := Fragment("@st.ModelTime")
		layout := types.NewStruct([]*types.Var{
			types.NewField(0, nil, "Ticks", types.Typ[types.Uint64], false),
			types.NewField(0, nil, "Clock", types.Typ[types.Bool], false),
		}, nil)
		c.instant = types.NewNamed(types.NewTypeName(0, nil, name, nil), layout, nil)
	}
	return c.instant
}

func (c *compiler) now() string {
	t := "1"
	if c.clock {
		t = "w.Now"
	}
	return c.instantAt(t)
}
func (c *compiler) instantAt(t string) string {
	return Fragment("@st.ModelNow(%s)", t)
}

func (c *compiler) emitTime(x *ssa.Call, op clockOp) {
	op.Emit(c.line, x, c.expr, c.now(), func() {
		c.fail(fault{limit: true, text: "time.Time.Add leaves the years the model can represent"})
	})
	if len(c.gaps) > 0 && op.ReadsClock() && !c.observers[x.Parent()] {
		c.line("acted=true")
	}
}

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

func (op clockOp) ReadsClock() bool { return op == nowOp || op == sinceOp || op == untilOp }
func (op clockOp) IsNow() bool      { return op == nowOp }
func (op clockOp) CanFail() bool    { return op == addOp }

// Emit lowers a resolved time operation. The caller supplies the current
// instant and the exit to take if an addition exceeds the model range.
func (op clockOp) Emit(line func(string, ...any), call *ssa.Call, arg func(ssa.Value) string, now string, limit func()) {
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

func isTime(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	pkg := n.Obj().Pkg()
	return pkg != nil && pkg.Path() == "time" && pkg.Scope().Lookup("Time") == n.Obj()
}

// timerOrigin resolves direct operations on a locally constructed timer.
// A zero result leaves the instruction to the ordinary lowering rules.
func timerOrigin(ins ssa.Instruction) (start *ssa.Call, ticker bool) {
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
