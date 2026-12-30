package typed

import (
	"go/token"
	"go/types"
	"slices"
	"strconv"

	codegen "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

func deferredClose(d *ssa.Defer) bool {
	b, ok := d.Call.Value.(*ssa.Builtin)
	return ok && b.Object() == types.Universe.Lookup("close")
}

// Number only defers outside cycles. A loop between two registrations
// does not change their order or cause either to run more than once.
// A topological numbering lets a bit set encode both membership and
// order, including conditional registrations which join before return.
func (c *compiler) planDefers(fn *ssa.Function) error {
	if fn.Recover == nil {
		return nil
	}
	for _, b := range postorder(fn) {
		for _, ins := range slices.Backward(c.code(b)) {
			d, ok := ins.(*ssa.Defer)
			if !ok {
				continue
			}
			if !singleVisit(b) {
				return at(fn, d.Pos(), "defer in a loop")
			}
			if d.DeferStack != nil {
				return at(fn, d.Pos(), "need an ordinary defer stack")
			}
			if c.planRecovery(d) {
				// The final deferred call can redirect an exit to the recovery block.
			} else if _, literal := d.Call.Value.(*ssa.MakeClosure); literal {
				// Bind captures when the scan reaches the registration.
			} else if deferredClose(d) {
				c.deferOffer(d, "close")
				c.gaps[d] = true
			} else if kind, label, _ := c.atomicOp(d); kind == "Store" {
				c.deferOffer(d, label)
			} else if op, v := c.groupOperation(d); v == nil || op != c.group.done {
				if !c.mutexCall(d) && !c.planDeferredCall(d) {
					return at(fn, d.Pos(), "need a direct deferred release")
				}
			}
			if len(c.deferred) == 64 {
				return at(fn, d.Pos(), "too many deferred releases")
			}
			c.deferred = append(c.deferred, d)
		}
	}
	return nil
}

func postorder(fn *ssa.Function) []*ssa.BasicBlock {
	seen := make([]bool, len(fn.Blocks))
	order := make([]*ssa.BasicBlock, 0, len(fn.Blocks))
	var visit func(*ssa.BasicBlock)
	visit = func(b *ssa.BasicBlock) {
		if seen[b.Index] {
			return
		}
		seen[b.Index] = true
		for _, next := range b.Succs {
			visit(next)
		}
		order = append(order, b)
	}
	visit(fn.Blocks[0])
	return order
}

func (c *compiler) deferOffer(d *ssa.Defer, label string) {
	c.suspends = true
	pc := c.newPC()
	c.pc[d] = pc
	c.offers = append(c.offers, offer{d, pc, label, 1})
}

// A deferred operation may pause during unwinding. Keep the return
// site or panic in exit so the next Resume can finish unwinding.
func (c *compiler) resumeDefers() {
	if !c.suspends {
		return
	}
	c.line("unwind: switch s.exit{")
	for _, x := range c.exits {
		c.line("case %d:goto resume%d", c.pc[x], c.pc[x])
	}
	for _, d := range c.deferred {
		if r := c.recoveries[d.Parent()]; r.d == d && r.landing != 0 {
			c.line("case %d:w.release(id,s,%s,s.exit%s)", r.landing, c.level(d.Parent()), c.passActed())
		}
	}
	c.line("default:w.release(id,s,len(s.pending)-1,s.exit%s)", c.passActed())
	c.line("}")
	c.resumeRecovery()
	c.line("return")
}

func (c *compiler) runDefers(x *ssa.RunDefers, live []spill) {
	if c.suspends {
		c.saveDepth()
		c.save(live)
		c.line("resume%d:", c.pc[x])
	}
	c.line("if !w.release(id,s,%s,%d%s){return}", c.level(x.Parent()), c.pc[x], c.passActed())
	c.resumeRecovery()
	c.restore(live)
}

func (c *compiler) parkDefer(d *ssa.Defer) {
	pc := c.pc[d]
	c.line("if s.pc!=%d{s.pc=%d;s.exit=exit;return false};s.pc=0", pc, pc)
}

func (c *compiler) emitDefers(after map[ssa.Instruction][]spill) {
	if len(c.deferred) == 0 {
		return
	}
	extra := ""
	if len(c.gaps) > 0 {
		extra = ",acted *bool"
	}
	if len(c.rw.foreign) > 0 || c.cleanupChoice {
		extra += ",variant int"
	}
	c.line("func(w *%s) release(id int,s *%s,level int,exit %sPC%s)bool{", c.world, c.name, c.name, extra)
	c.line("for {")
	if c.suspends {
		c.line("s.exit=0")
	}
	for i, d := range c.deferred {
		c.line("if s.pending[level]&(1<<%d)!=0{", i)
		if r := c.recoveries[d.Parent()]; r.d == d {
			c.emitRecovery(r)
		} else if call, ok := c.deferredCalls[d]; ok {
			if call.consume {
				// A later defer recovered the panic. Earlier registrations
				// still run, and must see an ordinary actor return.
				c.line("if s.panicking(exit){exit=%d}", c.lastPC+1)
			} else if call.site != nil {
				pc := c.faultPC(c.panicFault(call.site))
				if call.conditional {
					c.line("if s.panicking(exit){exit=%d}", pc)
				} else {
					c.line("exit=%d", pc)
				}
			}
		} else if _, literal := d.Call.Value.(*ssa.MakeClosure); literal {
			c.emitCleanup(i, d, after)
		} else if use := c.mutex.uses[d]; use.cell != nil && use.op == c.mutex.lock {
			c.parkDefer(d)
			c.line("%s=true", use.cell.reference())
			if len(c.gaps) > 0 && c.mutex.observable {
				c.line("*acted=true")
			}
		} else if pc := c.pc[d]; pc != 0 && !c.gaps[d] {
			dst := c.cells[d.Call.Args[0]].reference()
			c.parkDefer(d)
			arg := d.Call.Args[1]
			if _, ok := arg.(*ssa.Const); ok {
				c.line("%s=%s", dst, c.expr(arg))
			} else {
				c.line("%s=s.arg%d[level];s.arg%d[level]=%s", dst, i, i, zeroValue(arg.Type()))
			}
			if len(c.gaps) > 0 {
				c.line("*acted=true")
			}
		} else if op, v := c.groupOperation(d); v != nil && op == c.group.done {
			field := v.field
			c.line("w.Shared.%s--; if w.Shared.%s<0{exit=%d}", field, field, c.faultPC(groupPanic(d)))
			if len(c.gaps) > 0 {
				c.line("if w.Shared.%s<=0{*acted=true}", field)
			}
		} else if c.rw.foreign[d] != 0 {
			c.releaseReader(d, nil)
		} else {
			release := c.rw.release[d]
			if release != 0 {
				c.line("if s.pc==%d{%s.Writer=0; s.pc=0;*acted=true}else{", release, c.mutex.uses[d].cell.reference())
			}
			if c.gaps[d] {
				c.line("if *acted{s.pc=%d;s.exit=exit;return false};s.pc=0", c.pc[d])
			}
			if len(c.gaps) > 0 {
				c.line("*acted=true")
			}
			if ch := c.closing[d]; ch != nil {
				// A panic during unwinding replaces the pending panic. The
				// remaining defers still run and may themselves suspend.
				if ch.id < 0 {
					c.line("exit=%d", c.faultPC(channelFault(d, "close of nil channel")))
				} else {
					c.line("if w.Channels.Ch%[1]d.Closed{exit=%[2]d};w.Channels.Ch%[1]d.Closed=true", ch.id, c.faultPC(channelFault(d, "close of closed channel")))
				}
			} else {
				c.emitUnlock(d, c.mutex.uses[d], "return false")
			}
			if release != 0 {
				c.line("%s.Writer=-1;s.pc=%d;s.exit=exit;return false}", c.mutex.uses[d].cell.reference(), release)
			}
		}
		c.line("s.pending[level]&^=1<<%d}", i)
	}
	c.line("if exit<=%d{s.pc=exit;return true}", c.lastPC)
	// A panic skips the normal return. Drop the frame's private
	// storage before a caller can recover and expose another snapshot.
	for _, a := range c.localOwners {
		v := c.cells[a]
		if v.stacked {
			c.line("s.%s[level]=%s", v.field, zeroValue(v.typ))
		} else if c.levels != nil {
			c.line("if level==%d{", c.levels[a.Parent()])
			c.clearLocal(v)
			c.line("}")
		} else {
			for _, call := range c.calls[a.Parent()] {
				c.line("if level>0 && s.callers[level-1]==%d{", c.pc[call])
				c.clearLocal(v)
				c.line("}")
			}
		}
	}
	c.line("if level==0{")
	if len(c.views.publications) != 0 || len(c.rw.owners) != 0 {
		c.line("if exit==%d{", c.lastPC+1)
		c.finishActor(nil)
		c.line("}")
	}
	if c.payload || c.textPayload {
		c.line("switch exit{")
		for i, f := range c.faults {
			if f.printed || f.value != nil {
				field := "payload"
				if f.printed || textType(f.value.Type()) {
					field = "text"
				}
				c.line("case %d:*s=%s{pc:exit,%s:s.%s};return false", c.lastPC+3+i, c.name, field, field)
			}
		}
		c.line("}")
	}
	c.line("*s=%s{pc:exit};return false};level--}}", c.name)
	if len(c.deferredCalls) > 0 || len(c.recoveries) > 0 {
		c.line("func(s *%s)panicking(exit %sPC)bool{switch exit{", c.name, c.name)
		for i, f := range c.faults {
			if f.panicType != "" {
				c.line("case %d:return true", c.lastPC+3+i)
			}
		}
		c.line("};return false}")
	}
}

func (c *compiler) registerDefer(x *ssa.Defer) {
	i := slices.Index(c.deferred, x)
	level := c.level(x.Parent())
	for _, v := range c.capturedOffsets(x) {
		c.line("s.capture%d_%s[%s]=%s", i, c.vars[v], level, c.vars[v])
	}
	if c.pc[x] != 0 && !c.gaps[x] && len(x.Call.Args) == 2 {
		if arg := x.Call.Args[1]; !isLiteral(arg) {
			c.line("s.arg%d[%s]=%s", i, level, c.expr(arg))
		}
	}
	c.line("s.pending[%s]|=1<<%d", level, i)
}

func isLiteral(v ssa.Value) bool {
	_, ok := v.(*ssa.Const)
	return ok
}

func (c *compiler) pending(fields fields, pc types.Type) {
	levels := int64(c.depth + 1)
	for i, d := range c.deferred {
		for _, v := range c.capturedOffsets(d) {
			fields["capture"+strconv.Itoa(i)+"_"+c.vars[v]] = types.NewArray(types.Typ[types.Int], levels)
		}
	}
	if c.suspends {
		fields["exit"] = pc
		for i, d := range c.deferred {
			if c.pc[d] != 0 && !c.gaps[d] && len(d.Call.Args) == 2 && !isLiteral(d.Call.Args[1]) {
				fields["arg"+strconv.Itoa(i)] = types.NewArray(d.Call.Args[1].Type().Underlying(), levels)
			}
		}
	}
	if n := len(c.deferred); n > 0 {
		t := types.Uint8
		for width := 8; width < n; width *= 2 {
			t++
		}
		fields["pending"] = types.NewArray(types.Typ[t], levels)
	}
}

func (c *compiler) level(fn *ssa.Function) string {
	if c.levels != nil {
		return strconv.Itoa(c.levels[fn])
	}
	return "int(depth)"
}

func (c *compiler) passActed() string {
	args := ""
	if len(c.gaps) > 0 {
		args = ",&acted"
	}
	if len(c.rw.foreign) > 0 || c.cleanupChoice {
		args += ",variant"
	}
	return args
}

type deferredCall struct {
	site        *ssa.Panic
	conditional bool
	consume     bool
}

func (c *compiler) closedFunction(call *ssa.CallCommon) *ssa.Function {
	fn, ok := call.Value.(*ssa.Function)
	if !ok || len(call.Args) != 0 {
		return nil
	}
	if impl := c.replacements[fn]; impl != nil {
		fn = impl
	}
	if functionPackage(fn) != c.pkg || len(fn.FreeVars) != 0 || fn.Signature.Results().Len() != 0 || c.intrinsic != nil && c.intrinsic(fn) {
		return nil
	}
	return fn
}

// A panic from a deferred function replaces the pending panic. In
// contrast, recover called one level below it has no effect, provided
// the result is discarded and neither function does any other work.
func (c *compiler) planDeferredCall(d *ssa.Defer) bool {
	fn := c.closedFunction(&d.Call)
	if fn == nil {
		return false
	}
	consume := c.actors[d.Parent()] && c.discardsRecovery(fn)
	site, test := codegen.DeferredPanic(fn)
	if site != nil {
		if test == token.EQL || !c.panicBox(site.X.(*ssa.MakeInterface)) {
			return false
		}
	} else if !consume {
		outer := codegen.SoleCall(fn)
		if outer == nil {
			return false
		}
		if _, controlled := c.controls[outer]; controlled {
			return false
		}
		nested := c.closedFunction(&outer.Call)
		if nested == nil || !c.discardsRecovery(nested) {
			return false
		}
	}
	if c.deferredCalls == nil {
		c.deferredCalls = map[*ssa.Defer]deferredCall{}
	}
	c.deferredCalls[d] = deferredCall{site: site, conditional: test == token.NEQ, consume: consume}
	return true
}
