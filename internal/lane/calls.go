package lane

import (
	"encoding/binary"

	"golang.org/x/tools/go/ssa"
)

// Context identifies a call across passes of one scan. Objects allocated
// by two callers have different owners even at the same instruction.
type Context struct {
	Function *ssa.Function
	Escaped  bool
	group    int
	loose    bool
	inputs   string
}

// Call uses the identities of interned facts. Separate the captures from
// the arguments so moving a value between them changes the key.
func Call(fn *ssa.Function, group int, escaped, loose bool, free, args []*Fact) Context {
	var buf [64]byte
	key := binary.AppendUvarint(buf[:0], uint64(len(free)))
	for _, f := range free {
		key = binary.AppendUvarint(key, uint64(f.number()))
	}
	for _, f := range args {
		key = binary.AppendUvarint(key, uint64(f.number()))
	}
	return Context{Function: fn, Escaped: escaped, group: group, loose: loose, inputs: string(key)}
}

// Summary describes a call's effect on scheduling and the value it returns.
type Summary struct {
	Parks  bool // the call can reach a scheduling point
	Acts   bool // the call changes something outside itself
	Fails  bool // the call can end the run
	Result *Fact
}

type estimate struct {
	summary       Summary
	running, used bool
}

// Calls solves recursive calls for one scan. Each pass gets new results,
// but widening persists so the next pass starts with fewer contexts.
type Calls struct {
	estimates map[Context]*estimate
	order     []Context
	counts    map[*ssa.Function]int
	wide      map[*ssa.Function]bool
	widened   bool
	failed    bool
}

func (c *Calls) BeginPass() {
	c.estimates = map[Context]*estimate{}
	c.order = nil
	c.counts = map[*ssa.Function]int{}
	c.widened, c.failed = false, false
}

// Wide tells the caller to drop numeric arguments and group allocations
// by actor instead of by call. Widened requests another pass.
func (c *Calls) Wide(fn *ssa.Function) bool { return c.wide[fn] }
func (c *Calls) Widened() bool              { return c.widened }

// Resolve returns the current estimate on a recursive edge. A change to
// that estimate invalidates the calls that used it. Report false when
// the scan exceeds its depth, size or convergence budget.
func (c *Calls) Resolve(key Context, depth int, body func() Summary) (Summary, bool) {
	if c.failed {
		return Summary{}, false
	}
	if e := c.estimates[key]; e != nil {
		e.used = e.used || e.running
		return e.summary, true
	}
	if depth > 200 || len(c.estimates) > 10000 {
		c.failed = true
		return Summary{}, false
	}
	fn := key.Function
	if c.counts[fn]++; c.counts[fn] > 50 && !c.wide[fn] {
		if c.wide == nil {
			c.wide = map[*ssa.Function]bool{}
		}
		c.wide[fn], c.widened = true, true
	}
	e := &estimate{running: true}
	c.estimates[key] = e
	mark := len(c.order)
	for range 20 {
		next := body()
		if c.failed {
			return Summary{}, false
		}
		if !e.used || next == e.summary {
			e.summary, e.running = next, false
			c.order = append(c.order, key)
			return next, true
		}
		for _, k := range c.order[mark:] {
			delete(c.estimates, k)
		}
		c.order = c.order[:mark]
		e.summary, e.used = next, false
	}
	c.failed = true
	return Summary{}, false
}
