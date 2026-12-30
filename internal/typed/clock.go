package typed

import (
	link "github.com/loov/schedtest/internal/compiler"
	modelruntime "github.com/loov/schedtest/internal/runtime"
	"golang.org/x/tools/go/ssa"
)

func (c *compiler) sleeping(ins ssa.Instruction) bool {
	if !c.clock {
		return false
	}
	x, ok := ins.(*ssa.Call)
	return ok && c.callee(x) != nil && c.callee(x).Object() == c.sleep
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

func (c *compiler) bindClock(src *link.Source) {
	src.Line(`delay:=func(w *@worldSSA)@time.Duration{
	var d int64
	for i:=range w.Actors{
		if next:=w.Actors[i].wake-w.Now;next>0&&(d==0||next<d){d=next}
	}
	return @time.Duration(d)
	}
	observe.Delay=delay
	m.Delay=func(w @worldSSA)@time.Duration{return delay(&w)}
	m.ClockAccess=func(@worldSSA)@st.Access{return @st.Access{Unknown:true}}`)
}
