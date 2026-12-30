package typed

import (
	"go/token"
	"go/types"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

type recovery struct {
	d       *ssa.Defer
	dest    ssa.Value
	assign  bool
	landing int
}

// The first registration runs last. On recovery there is no remaining
// work in this frame, so we can branch directly to SSA's recovery block.
func (c *compiler) planRecovery(d *ssa.Defer) bool {
	fn := d.Parent()
	if d.Block() != fn.Blocks[0] || len(d.Call.Args) != 0 {
		return false
	}
	for _, ins := range c.code(d.Block()) {
		if ins == d {
			break
		}
		if _, earlier := ins.(*ssa.Defer); earlier {
			return false
		}
	}
	r := recovery{d: d}
	if lit, ok := d.Call.Value.(*ssa.MakeClosure); ok {
		if !onlyDefer(lit, d) || c.intrinsic != nil && c.intrinsic(d.Call.StaticCallee()) {
			return false
		}
		assign, ok := fixed.RecoverBool(lit)
		if !ok {
			return false
		}
		r.assign, r.dest = assign, lit.Bindings[0]
	} else {
		body := c.closedFunction(&d.Call)
		if body == nil {
			return false
		}
		call := fixed.SoleCall(body)
		if call == nil {
			return false
		}
		if _, controlled := c.controls[call]; controlled {
			return false
		}
		b, ok := call.Call.Value.(*ssa.Builtin)
		if !ok || b.Object() != types.Universe.Lookup("recover") {
			return false
		}
	}
	// Unwinding discards ordinary registers. Only the captured result
	// cell remains available to the implicit return.
	for _, ins := range c.code(fn.Recover) {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Return:
		case *ssa.UnOp:
			if x.Op != token.MUL || x.X != r.dest {
				return false
			}
		default:
			return false
		}
	}
	if c.memory && r.dest != nil {
		c.deferOffer(d, "write")
	}
	if c.recoveries == nil {
		c.recoveries = map[*ssa.Function]recovery{}
	}
	if !c.actors[fn] {
		r.landing = c.newPC()
	}
	c.recoveries[fn] = r
	return true
}

func (c *compiler) skipRecovery(b *ssa.BasicBlock) bool {
	return b == b.Parent().Recover && len(b.Preds) == 0 && c.recoveries[b.Parent()].landing == 0
}

func (c *compiler) emitRecovery(r recovery, i int) {
	c.line("panicking:=s.panicking(exit)")
	if !r.assign {
		c.line("if panicking{")
	}
	if r.dest != nil {
		if pc := c.pc[r.d]; pc != 0 {
			c.line("if s.pc!=%d{s.pc=%d;s.exit=exit;return false};s.pc=0", pc, pc)
			if len(c.gaps) > 0 {
				c.line("*acted=true")
			}
		}
		c.line("%s=panicking", c.cells[r.dest].reference())
	}
	if r.assign {
		c.line("if panicking{")
	}
	if r.landing == 0 {
		c.line("*s=%s{pc:%d};return false}", c.name, c.lastPC+1)
		return
	}
	c.line("s.pending[level]&^=1<<%d;s.pc=%d", i, r.landing)
	if c.levels == nil {
		c.line("clear(s.callers[level:]);s.depth=%s(level)", word(c.depth).String())
	}
	if c.textPayload {
		c.line(`s.text=""`)
	}
	if c.payload {
		c.line("s.payload=0")
	}
	c.line("return true}")
}

// A recovered panic returns to the caller in the same scheduler step,
// even when a deferred call parked while unwinding.
func (c *compiler) resumeRecovery() {
	for _, d := range c.deferred {
		r := c.recoveries[d.Parent()]
		if r.d != d || r.landing == 0 {
			continue
		}
		c.line("if s.pc==%d{s.pc=0", r.landing)
		if c.levels == nil {
			c.line("depth=s.depth")
		}
		c.line("goto block%d}", c.blocks[d.Parent().Recover])
	}
}
