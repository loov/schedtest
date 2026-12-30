package typed

import (
	"fmt"
	"go/types"

	codegen "github.com/loov/schedtest/internal/compiler"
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

func (c *compiler) bindClock(src *codegen.Source) {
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
		name := c.world + "Time"
		if c.linked {
			name = codegen.Fragment("@st.ModelTime")
		}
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
	if c.linked {
		return codegen.Fragment("@st.ModelNow(%s)", t)
	}
	return fmt.Sprintf("%s{Ticks:uint64(%s+%d),Clock:true}", c.instantType(), t, modelruntime.TimeEpoch)
}

func (c *compiler) emitTime(x *ssa.Call, op codegen.ClockOp) {
	op.Emit(c.line, x, c.expr, c.now(), func() {
		c.fail(fault{limit: true, text: "time.Time.Add leaves the years the model can represent"})
	})
	if len(c.gaps) > 0 && op.ReadsClock() && !c.observers[x.Parent()] {
		c.line("acted=true")
	}
}
