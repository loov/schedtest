package compiler

import (
	"fmt"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// An actor may start early if it only parks at a private gate.
// Keep checks, communication, shared lane frames and moving roots
// out of the proof. Only the original callbacks can use it.
func (e *emitter) bindEntry() {
	var ranges []string
	if !e.needsCheck() && len(e.checks) == 0 && !e.hasChannels() && e.lanes == nil && len(e.sites) == 0 {
		for _, b := range e.groups {
			if b.independentEntry() {
				ranges = append(ranges, fmt.Sprintf("id >= %d && id < %d", b.first, b.end))
			}
		}
	}
	if len(ranges) == 0 {
		e.line("@st.BindEntry(&m,nil)")
		return
	}
	e.line("@st.BindEntry(&m,func(id int)bool{return %s})", strings.Join(ranges, " || "))
}

// Require the first instruction to be the gate itself. In particular,
// a load before Lock or a computed choice count could depend on an
// earlier writer. The lock operation runs only on the next resume.
func (b *body) independentEntry() bool {
	if len(b.gates) < 2 || b.gates[0].read != 0 || b.gates[0].write != 0 {
		return false
	}
	g := b.gates[1]
	for _, ins := range b.blocks[0].Instrs {
		if _, debug := ins.(*ssa.DebugRef); debug {
			continue
		}
		if ins != g.at {
			return false
		}
		if op := b.mutex[ins]; op != nil {
			return op.mode == plainLock && !op.try && !op.release
		}
		call, ok := ins.(*ssa.Call)
		return ok && b.actorMethod(call, "Choose") && g.choices == nil
	}
	return false
}
