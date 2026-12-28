package ssac

import "golang.org/x/tools/go/ssa"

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
