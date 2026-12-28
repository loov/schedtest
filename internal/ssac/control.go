package ssac

import "golang.org/x/tools/go/ssa"

// CallControl replaces an analyzed direct call. An empty Reject yields
// once. Otherwise the name identifies the violation if execution reaches
// the call. Arguments have already been evaluated at this instruction.
type CallControl struct {
	Call   *ssa.Call
	Reject string
}

type callControl struct {
	ssa.Instruction
	sleep  ssa.Value
	Reject string
}

func (c *callControl) Operands(dst []*ssa.Value) []*ssa.Value {
	if c.sleep != nil {
		return append(dst, &c.sleep)
	}
	return dst
}

func (e *emitter) controlled(call *ssa.Call) bool {
	_, ok := e.controls[call]
	return ok
}

// Inspect the original call before cloning a helper's instruction stream.
// A replacement in another invocation cannot change the call identity.
func (p *expansion) control(call *ssa.Call, subst func(ssa.Value) ssa.Value) bool {
	op, ok := p.e.controls[call]
	if !ok {
		if isAfter(call) {
			p.after(call)
			return true
		}
		return p.sleep(call, subst)
	}
	if p.end == 0 {
		fail(p.fn, call, "configured call in a check")
	}
	if op.Reject != "" {
		for _, use := range *call.Referrers() {
			if _, debug := use.(*ssa.DebugRef); !debug {
				fail(p.fn, call, "result of rejected call must be discarded")
			}
		}
		p.e.assertions = true
	}
	p.e.loweredControls[call] = true
	p.code = append(p.code, &callControl{Instruction: call, Reject: op.Reject})
	return true
}
