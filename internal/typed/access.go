package typed

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strconv"
	"strings"

	codegen "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// Keep the wait set separate from the buffers. Parking an actor
// changes the set but leaves every queue alone. Interning the whole
// record would save another copy of every buffer on each park.
type journal struct {
	storage           map[*cell]uint64
	lane              *cell
	fields            []string
	shared, wait, all uint64
	columns, first    uint64
	rows, keys        uint64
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
	if len(c.tables) == 0 && (c.mutex.observable || slices.ContainsFunc(c.shared, func(v *cell) bool { return v.array || v.table != nil && v.table.slots() })) {
		j.storage = map[*cell]uint64{}
		if len(c.timers) > 0 {
			j.shared |= add("Shared.timers")
		}
		for _, v := range c.shared {
			if m := v.table; m != nil && m.slots() && len(j.fields)+len(m.keys) <= 64 {
				var mask uint64
				for i := range m.keys {
					mask |= add(fmt.Sprintf("Shared.%s[%d]", v.field, i))
				}
				j.storage[v] = mask
				j.keys |= mask
				j.shared |= mask
				continue
			}
			// Keep a private row with its frame when the array covers
			// all actors. A step already refreshes that frame.
			if j.lane == nil && c.privateColumn(v) && len(v.members) == len(c.entries) && wordScalar(v.member(0).typ) {
				j.lane = v
				j.storage[v] = 0
				continue
			}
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
			// Rows can be independent without being interchangeable.
			// Keep each row together, including writes through a slice.
			if v.array && len(v.members) > 0 && len(j.fields)+len(v.members) <= 64 && v.member(0).array {
				var mask uint64
				for _, row := range v.members {
					bit := add("Shared." + row.field)
					j.storage[row] = bit
					mask |= bit
				}
				j.storage[v] = mask
				j.rows |= mask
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

func (c *compiler) addressMask(j journal, addr ssa.Value, id int) uint64 {
	v := c.cells[addr]
	if v != nil && v.backing != nil {
		v = v.backing
	}
	if v != nil && v.array && id >= 0 && j.rows != 0 {
		if row, ok := v.indexValue.(*ssa.IndexAddr); ok {
			if index, ok := row.Index.(*ssa.Call); ok && index.Call.StaticCallee() != nil && index.Call.StaticCallee().Object() == c.index {
				if base := c.cells[row.X]; base != nil && id < len(base.members) {
					v = base.member(id)
				}
			}
		}
	}
	if mask, ok := j.storage[v]; ok {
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
	if ch.bindings != nil {
		var mask uint64
		for _, v := range ch.bindings {
			mask |= channelMask(v)
		}
		return mask
	}
	if ch.id < 0 {
		return 0
	}
	return uint64(1) << ch.id
}

func (c *compiler) emitAccess(src *codegen.Source, j journal) {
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
	if j.lane != nil {
		src.Line("for i:=range %s{@st.TrackLane(j,&w.Actors[i],&w.Shared.%s[i])}}", actors, j.lane.field)
	} else {
		src.Line("for i:=range %s{@st.TrackPart(j,&w.Actors[i])}}", actors)
	}
	src.Line("access:=func(s *@worldSSA,id int)@st.Access{")
	if len(j.fields) > 64 || len(c.timers) > 0 {
		src.Line("return @st.Access{Unknown:true}}")
		return
	}
	if len(c.slots) > 0 || c.views.pool != nil || len(c.nodes.kinds) > 0 {
		src.Line("return @st.Access{Probe:true,Read:%d,Write:%d}}", j.all, j.all)
		return
	}
	// A sender or receiver outside the lane group has no private row.
	// Shifting by its actor ID could name a different column or even a
	// bit past the end of the journal.
	shift := "id"
	if j.columns != 0 && c.lanes.count < len(c.entries) {
		src.Line("row:=id-%d;if uint(row)>=%d{row=64}", c.lanes.first, c.lanes.count)
		shift = "row"
	}
	maskExpr := func(mask uint64) string {
		shared := mask &^ j.columns
		if rows := mask & j.first; rows != 0 {
			return fmt.Sprintf("%d|uint64(%d)<<%s", shared, rows, shift)
		}
		return strconv.FormatUint(shared, 10)
	}
	if j.all != 0 {
		byMask := map[uint64][]string{}
		if j.rows|j.keys != 0 {
			src.Line("if s.Actors[id].pc==0{switch id{")
			for id, e := range c.entries {
				read, write := c.effects(j, c.code(e.fn.Blocks[0])[0], false, id)
				src.Line("case %d:return @st.Access{Read:%d,Write:%s}", id, read, maskExpr(write))
			}
			src.Line("}}")
		} else {
			var entry uint64
			for fn := range c.actors {
				_, write := c.effects(j, c.code(fn.Blocks[0])[0], false, -1)
				entry |= write
			}
			byMask[entry] = []string{"0"}
		}
		for _, g := range c.offers {
			_, mask := c.effects(j, g.ins, true, -1)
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
func (c *compiler) effects(j journal, first ssa.Instruction, resume bool, id int) (uint64, uint64) {
	if _, d := first.(*ssa.Defer); d || c.cleanup(first.Parent()) {
		return j.all, j.all
	}
	read := j.all
	if id >= 0 && len(c.checks) == 0 && len(c.deferred) == 0 {
		read &^= j.rows | j.keys
	}
	var mask uint64
	// A fault can start unwinding before the next explicit RunDefers.
	for _, ch := range c.closing {
		mask |= channelMask(ch)
	}
	// Starting a deferred receive parks the actor. Only the later
	// resumption of the cleanup can change a channel buffer.
	for ins := range c.comm {
		if c.cleanup(ins.Parent()) {
			mask |= j.wait
			break
		}
	}
	seen := map[ssa.Instruction]bool{}
	var walk func([]ssa.Instruction)
	walk = func(code []ssa.Instruction) {
		for _, ins := range code {
			if seen[ins] || mask == j.all {
				return
			}
			seen[ins] = true
			if len(c.deferred) > 0 && c.nilCheck(ins) != nil {
				mask |= j.shared
			}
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
					if e.ch.canClose() && e.send != nil {
						mask |= j.shared
					}
				}
				continue
			}
			if c.omit[ins] {
				continue
			}
			if m := c.mapOps[ins]; m != nil && m.local == nil {
				bits, write := j.mapAccess(m, ins)
				if write {
					mask |= bits
				} else {
					read |= bits
				}
				continue
			}
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.Phi, *ssa.Extract, *ssa.MakeInterface, *ssa.Field, *ssa.FieldAddr, *ssa.Alloc, *ssa.Defer, *ssa.ChangeType:
			case *ssa.Slice:
				if len(c.deferred) > 0 && (c.cells[x] == nil || c.vars[x] != "") {
					mask |= j.shared
				}
			case *ssa.Convert:
				if _, slice := x.X.Type().Underlying().(*types.Slice); slice {
					read |= c.addressMask(j, x.X, id)
				}
			case *ssa.BinOp:
				if !plainBinary(x) {
					mask |= j.shared
				}
			case *ssa.UnOp:
				switch x.Op {
				case token.MUL:
					if read != j.all {
						read |= c.addressMask(j, x.X, id)
					}
				case token.NOT, token.SUB, token.XOR:
				default:
					mask = j.all
				}
			case *ssa.Store:
				mask |= c.addressMask(j, x.Addr, id)
			case *ssa.IndexAddr:
				if len(c.deferred) > 0 {
					mask |= j.shared
				}
			case *ssa.RunDefers, *ssa.Panic:
				mask |= j.shared
			case *ssa.Jump, *ssa.If:
				for _, next := range x.Block().Succs {
					walk(c.code(next))
				}
			case *ssa.Return:
				if c.actors[x.Parent()] && (len(c.rw.owners) > 0 || len(c.views.publications) > 0) {
					mask |= j.shared
				}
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
				if leaf, ok := c.direct[x]; ok || extremum(x) != "" {
					if leaf.read != nil {
						read |= j.shared
					}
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
						for _, body := range c.targets(x) {
							walk(c.code(body.Blocks[0]))
						}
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
	return read | mask, mask
}

// Computed keys, len, clear and iteration can touch the whole map.
func (j journal) mapAccess(m *table, ins ssa.Instruction) (uint64, bool) {
	bits := j.storage[m.storage]

	var key ssa.Value
	var write bool
	switch x := ins.(type) {
	case *ssa.MapUpdate:
		key, write = x.Key, true
	case *ssa.Lookup:
		key = x.Index
	case *ssa.Call:
		switch x.Call.Value.(*ssa.Builtin).Object() {
		case types.Universe.Lookup("delete"):
			key, write = x.Call.Args[1], true
		case types.Universe.Lookup("clear"):
			write = true
		}
	}
	if bits == 0 {
		return j.shared, write
	}
	if bits&j.keys != 0 {
		if i := m.slot(key); i >= 0 {
			bits = (bits & -bits) << i
		}
	}
	return bits, write
}
