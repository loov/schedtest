package ssac

import (
	"go/constant"

	"golang.org/x/tools/go/ssa"
)

// Sleep parks at the call. A deadline makes the wake gate runnable,
// leaving the scheduler free to advance to a later deadline first.
func (p *expansion) sleep(call *ssa.Call) bool {
	fn, ok := call.Call.Value.(*ssa.Function)
	if !ok || fn.Pkg == nil || fn.Pkg.Pkg.Path() != "time" || fn.Object() == nil || fn.Pkg.Pkg.Scope().Lookup("Sleep") != fn.Object() {
		return false
	}
	if p.end == 0 || p.e.lanes != nil {
		fail(p.fn, call, "time.Sleep needs a fixed actor")
	}
	arg, ok := call.Call.Args[0].(*ssa.Const)
	if !ok {
		fail(p.fn, call, "time.Sleep needs a constant duration")
	}
	d, ok := constant.Int64Val(arg.Value)
	if !ok {
		fail(p.fn, call, "invalid sleep duration")
	}
	p.e.clock = true
	if d <= 0 {
		p.elided[p.block]++
		return true
	}
	p.code = append(p.code, &callControl{Instruction: call, sleep: d})
	return true
}

func (e *emitter) parkSleep(d int64) {
	e.line("if s.Clock.Now>st.SSALastClock-%d{s.Clock.Wake[c.Actor]=st.SSALastClock}else{s.Clock.Wake[c.Actor]=s.Clock.Now+%d}", d, d)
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
