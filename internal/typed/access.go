package typed

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strconv"
	"strings"

	link "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// Keep the wait set separate from the buffers. Parking an actor
// changes the set but leaves every queue alone. Interning the whole
// record would save another copy of every buffer on each park.
type journal struct {
	storage           map[*cell]uint64
	fields            []string
	shared, wait, all uint64
	columns, first    uint64
}

func (c *compiler) journal() journal {
	var j journal
	add := func(field string) uint64 {
		j.fields = append(j.fields, field)
		bit := uint64(1) << (len(j.fields) - 1)
		j.all |= bit
		return bit
	}
	for _, ch := range c.channels {
		add(fmt.Sprintf("Channels.Ch%d", ch.id))
	}
	if len(c.ops) > 0 {
		j.wait = add("Channels.Wait")
	}
	if c.clock {
		add("Now")
	}
	// A slice backing and the scalar that summarizes it often change
	// independently. Intern each part once instead of indexing every
	// combination of their values. Captures in tables may alias.
	if len(c.tables) == 0 && (c.mutex.observable || slices.ContainsFunc(c.shared, func(v *cell) bool { return v.array })) {
		j.storage = map[*cell]uint64{}
		if len(c.timers) > 0 {
			j.shared |= add("Shared.timers")
		}
		for _, v := range c.shared {
			// A proven private column changes only at the actor's index.
			// Reserve consecutive bits so Access can select that one row.
			if c.privateColumn(v) && len(j.fields)+len(v.members) <= 64 {
				var mask uint64
				for _, member := range v.members {
					mask |= add("Shared." + member.field)
				}
				j.storage[v] = mask
				j.columns |= mask
				j.first |= mask & -mask
				j.shared |= mask
				continue
			}
			mask := add("Shared." + v.field)
			j.shared |= mask
			j.storage[v] = mask
			if v.array && v.physicalLen() > 64 && len(c.appends) == 0 && len(c.deferred) == 0 {
				if c.tracked == nil {
					c.tracked = map[*cell]int{}
				}
				c.tracked[v] = len(j.fields) - 1
			}
		}
	} else if len(c.shared) > 0 || len(c.timers) > 0 {
		j.shared = add("Shared")
	}
	return j
}

func (c *compiler) storeMask(j journal, addr ssa.Value) uint64 {
	v := c.cells[addr]
	if v != nil && v.backing != nil {
		v = v.backing
	}
	if mask := j.storage[v]; mask != 0 {
		return mask
	}
	return j.shared
}

// Once a field has one Touch the journal trusts every write to have
// its own Touch, including writes through a slice or a helper argument.
func (c *compiler) touch(v *cell) {
	if field, ok := c.tracked[v.backing]; ok {
		c.line("j.Touch(%d,%s)", field, v.subscript)
	}
}

func channelMask(ch *channel) uint64 {
	if ch.id < 0 {
		return 0
	}
	return uint64(1) << ch.id
}

func (c *compiler) emitAccess(src *link.Source, j journal) {
	src.Line("bind:=func(j *@st.Journal,w *@worldSSA){")
	arrays := map[int]bool{}
	for _, i := range c.tracked {
		arrays[i] = true
	}
	for i, field := range j.fields {
		if arrays[i] {
			src.Line("@st.TrackArray(j,w.%s[:])", field)
		} else {
			src.Line("@st.TrackPart(j,&w.%s)", field)
		}
	}
	// The last m.Actors parts are the actor frames. Inactive capacity
	// must not shift those indices when a case selects a smaller group.
	actors := "w.Actors"
	if c.groupSize != "" {
		actors = "active"
	}
	src.Line("for i:=range %s{@st.TrackPart(j,&w.Actors[i])}}", actors)
	src.Line("access:=func(s *@worldSSA,id int)@st.Access{")
	if len(j.fields) > 64 || len(c.timers) > 0 {
		src.Line("return @st.Access{Unknown:true}}")
		return
	}
	maskExpr := func(mask uint64) string {
		shared := mask &^ j.columns
		if rows := mask & j.first; rows != 0 {
			return fmt.Sprintf("%d|uint64(%d)<<id", shared, rows)
		}
		return strconv.FormatUint(shared, 10)
	}
	if j.all != 0 {
		// Include all possible reads, including the checks after each step.
		var entry uint64
		for fn := range c.actors {
			entry |= c.writes(j, c.code(fn.Blocks[0])[0], false)
		}
		byMask := map[uint64][]string{entry: {"0"}}
		for _, g := range c.offers {
			mask := c.writes(j, g.ins, true)
			byMask[mask] = append(byMask[mask], strconv.Itoa(g.pc))
		}
		delete(byMask, j.all)
		if len(byMask) > 0 {
			src.Line("switch s.Actors[id].pc{")
			for _, mask := range slices.Sorted(maps.Keys(byMask)) {
				src.Line("case %s:return @st.Access{Read:%d,Write:%s}", strings.Join(byMask[mask], ","), j.all, maskExpr(mask))
			}
			src.Line("}")
		}
	}
	src.Line("return @st.Access{Read:%d,Write:%s}}", j.all, maskExpr(j.all))
}

// Follow execution from entry or the resumed instruction up to the
// next gate. A conditional gap can be skipped. A return may resume
// any caller. Account for all writes if an effect is unknown.
func (c *compiler) writes(j journal, first ssa.Instruction, resume bool) uint64 {
	if _, d := first.(*ssa.Defer); d || c.cleanup(first.Parent()) {
		return j.all
	}
	var mask uint64
	seen := map[ssa.Instruction]bool{}
	var walk func([]ssa.Instruction)
	walk = func(code []ssa.Instruction) {
		for _, ins := range code {
			if seen[ins] || mask == j.all {
				return
			}
			seen[ins] = true
			op := c.comm[ins]
			if op != nil {
				mask |= j.wait
			}
			if c.gates[ins] && !c.gaps[ins] && !c.sleeping(ins) && !(resume && ins == first) {
				return
			}
			if op != nil {
				for _, e := range op.endpoints {
					mask |= channelMask(e.ch)
					if e.ch.closes && e.send != nil {
						mask |= j.shared
					}
				}
				continue
			}
			if c.omit[ins] {
				continue
			}
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.Phi, *ssa.Extract, *ssa.MakeInterface, *ssa.FieldAddr, *ssa.Convert, *ssa.Alloc, *ssa.Defer, *ssa.ChangeType, *ssa.Slice:
			case *ssa.BinOp:
				if !plainBinary(x) {
					mask |= j.shared
				}
			case *ssa.UnOp:
				switch x.Op {
				case token.MUL, token.NOT, token.SUB, token.XOR:
				default:
					mask = j.all
				}
			case *ssa.Store:
				mask |= c.storeMask(j, x.Addr)
			case *ssa.RunDefers, *ssa.Panic, *ssa.IndexAddr:
				mask |= j.shared
			case *ssa.Jump, *ssa.If:
				for _, next := range x.Block().Succs {
					walk(c.code(next))
				}
			case *ssa.Return:
				for _, call := range c.calls[x.Parent()] {
					if c.once.calls[call].callback != nil {
						mask |= j.shared
					}
					body := c.containing(call)
					walk(body[slices.Index(body, ssa.Instruction(call))+1:])
				}
			case *ssa.Call:
				if c.once.calls[x].callback != nil {
					mask = j.all
					return
				}
				if _, ok := c.direct[x]; ok {
					continue
				}
				if builtin, ch := c.channelBuiltin(x); ch != nil {
					if builtin == types.Universe.Lookup("close") {
						mask |= channelMask(ch) | j.shared
					}
					continue
				}
				if use := c.mutex.uses[x]; use.cell != nil && j.storage[use.cell] != 0 {
					mask |= j.storage[use.cell]
					continue
				}
				if kind, _, _ := c.atomicOp(x); kind != "" {
					if kind != "Load" {
						mask |= j.shared
					}
					continue
				}
				if c.appends[x] != nil {
					mask |= j.shared
					continue
				}
				fn := c.callee(x)
				if fn != nil {
					switch fn.Object() {
					case c.step, c.choose, c.index:
						continue
					}
					if c.pc[x] != 0 && !c.gates[x] {
						walk(c.code(fn.Blocks[0]))
						return
					}
				}
				mask = j.all
			default:
				mask = j.all
			}
		}
	}
	body := c.containing(first)
	walk(body[slices.Index(body, first):])
	return mask
}
