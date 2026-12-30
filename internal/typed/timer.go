package typed

import (
	"fmt"
	"go/token"
	"go/types"

	codegen "github.com/loov/schedtest/internal/compiler"
	modelruntime "github.com/loov/schedtest/internal/runtime"
	"golang.org/x/tools/go/ssa"
)

type timer struct {
	start  *ssa.Call
	slot   int
	ticker bool
}

func (tm *timer) due() string    { return fmt.Sprintf("w.Shared.timers[id][%d]", tm.slot) }
func (tm *timer) period() string { return fmt.Sprintf("w.Shared.timers[id][%d]", tm.slot+1) }

func (c *compiler) timerOperation(ins ssa.Instruction) (bool, error) {
	start, ticker := codegen.TimerSource(ins)
	if start == nil {
		return false, nil
	}
	if c.observers[ins.Parent()] || c.lanes != nil {
		return false, at(ins.Parent(), ins.Pos(), "need an actor-local timer")
	}
	if c.timerOps == nil {
		c.timerOps = map[ssa.Instruction]*timer{}
		c.timerReceive = map[ssa.Instruction]*timer{}
	}
	tm := c.timerOps[start]
	if ins == start {
		c.clock = true
		tm = &timer{start, c.timerSlots, ticker}
		c.timers = append(c.timers, tm)
		c.timerSlots++
		if ticker {
			c.timerSlots++
		}
	} else if tm == nil {
		return false, at(ins.Parent(), ins.Pos(), "need an initialized local timer")
	}
	c.timerOps[ins] = tm
	switch x := ins.(type) {
	case *ssa.Call:
		if _, ok := x.Call.Value.(*ssa.Builtin); ok {
			c.variable(x)
			return true, nil
		}
		if ticker && (x == start || len(x.Call.Args) == 2) && nonnegative(x.Call.Args[len(x.Call.Args)-1], -1) <= 0 {
			return false, at(x.Parent(), x.Pos(), "need a positive constant ticker interval")
		}
		if x != start {
			name := "Timer"
			if ticker {
				name = "Ticker"
			} else {
				c.variable(x)
			}
			if len(x.Call.Args) == 2 {
				name += ".Reset"
			} else {
				name += ".Stop"
			}
			c.pause(x, name, 1)
			c.gaps[x] = true
		}
	case *ssa.UnOp:
		if x.Op == token.ARROW {
			c.pause(x, "channel", 1)
			c.variable(x)
			c.timerReceive[x] = tm
		} else {
			c.access(x, "read")
		}
	}
	return true, nil
}

// Repeated calls may share a deadline slot only if the receive always
// consumes the previous deadline before another timer is created.
func (c *compiler) validateTimers(live map[ssa.Instruction]liveSet) error {
	once := func(x ssa.Instruction) bool {
		seen := map[*ssa.Function]bool{}
		for singleVisit(x.Block()) {
			fn := x.Parent()
			if c.actors[fn] {
				return true
			}
			if seen[fn] || len(c.calls[fn]) != 1 {
				return false
			}
			seen[fn] = true
			x = c.calls[fn][0]
		}
		return false
	}
	for _, tm := range c.timers {
		if !once(tm.start) {
			var previous ssa.Instruction
			consumed := false
			for _, ins := range c.code(tm.start.Block()) {
				if _, debug := ins.(*ssa.DebugRef); debug {
					continue
				}
				if previous == tm.start && c.timerReceive[ins] == tm {
					consumed = true
				}
				previous = ins
			}
			if !consumed {
				return at(tm.start.Parent(), tm.start.Pos(), "overlapping local timers")
			}
		}
		for _, calls := range c.calls {
			for _, call := range calls {
				if live[call][tm.start] {
					return at(call.Parent(), call.Pos(), "timer live across a helper call")
				}
			}
		}
	}
	return nil
}

func (c *compiler) emitTimer(ins ssa.Instruction, tm *timer) {
	slot := tm.due()
	deadline := func(d string) {
		c.line("%s=w.Now+min(max(int64(0),%s),%d-w.Now)", slot, d, modelruntime.LastClock)
	}
	switch x := ins.(type) {
	case *ssa.FieldAddr:
		return
	case *ssa.UnOp:
		if x.Op != token.ARROW {
			return
		}
		c.line("%s=%s", c.vars[x], c.instantAt(slot))
		if !tm.ticker {
			c.line("%s=0", slot)
		} else {
			c.line("if w.Now==%d{%s=0}else{", modelruntime.LastClock, slot)
			period := tm.period()
			deadline(period + "-(w.Now-" + slot + ")%" + period)
			c.line("}")
		}
	case *ssa.Call:
		if _, ok := x.Call.Value.(*ssa.Builtin); ok {
			c.line("%s=0", c.vars[x])
			return
		}
		if x != tm.start && !tm.ticker {
			c.line("%s=%s!=0", c.vars[x], slot)
		}
		if x != tm.start && len(x.Call.Args) == 1 {
			c.line("%s=0", slot)
			if tm.ticker {
				c.line("%s=0", tm.period())
			}
		} else {
			d := c.expr(x.Call.Args[len(x.Call.Args)-1])
			deadline(d)
			if tm.ticker {
				c.line("%s=%s", tm.period(), d)
			}
		}
	}
	if len(c.gaps) > 0 {
		c.line("acted=true")
	}
}

func (c *compiler) timerRow() types.Type {
	return types.NewArray(types.Typ[types.Int64], int64(c.timerSlots))
}

// A dropped one-shot timer still drives the clock until it is due.
// After that only actors with a live handle can observe its timestamp.
func (c *compiler) expireTimers(live map[ssa.Instruction]liveSet) {
	c.line("func(w *%s)expire(){for id:=range w.Actors{", c.world)
	for _, tm := range c.timers {
		c.line("{")
		if !tm.ticker {
			c.line("if due:=%s;due!=0 && due<=w.Now{", tm.due())
		}
		c.line("switch w.Actors[id].pc{")
		for _, g := range c.offers {
			if live[g.ins][tm.start] {
				c.line("case %d:", g.pc)
			}
		}
		c.line("default:%s=0", tm.due())
		if tm.ticker {
			c.line("%s=0", tm.period())
		}
		c.line("}")
		if !tm.ticker {
			c.line("}")
		}
		c.line("}")
	}
	c.line("}}")
}

func (c *compiler) timerDelay(src *codegen.Source) {
	for _, g := range c.offers {
		if c.timerOps[g.ins] != nil && c.gaps[g.ins] {
			src.Line("if w.Actors[i].pc==%d{return 0}", g.pc)
		}
	}
	for _, tm := range c.timers {
		if tm.ticker {
			src.Line("switch w.Actors[i].pc{")
			for _, g := range c.offers {
				if c.timerReceive[g.ins] == tm {
					src.Line("case %d:", g.pc)
				}
			}
			src.Line("default:goto skip%d}", tm.slot)
		}
		src.Line("if next:=w.Shared.timers[i][%d]-w.Now;next>0&&(d==0||next<d){d=next}", tm.slot)
		if tm.ticker {
			src.Line("skip%d:", tm.slot)
		}
	}
}
