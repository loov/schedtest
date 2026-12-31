package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/ssa"
)

type actorGroup struct{ first, end int }

// A case-sized group reserves space for the largest input. Verification,
// ordering and representative selection must all stop at the active end.
func (c *compiler) groupEnd(g actorGroup) string {
	if c.groupSize != "" && g.first == c.groupStart {
		return "active"
	}
	return fmt.Sprint(g.end)
}

type lanes struct {
	indices      map[ssa.Value]bool
	sharedRows   bool
	pins         []int
	index        *ssa.FreeVar
	exchange     bool
	first, count int
	inferred     bool
	columns      []*cell
}

// A lane declaration is also a claim for Verify to test. Retain the
// actor range even when an observer makes every position distinct.
func (s *initializer) declareLanes(x *ssa.Call, infer bool) error {
	args := x.Call.Args
	if len(args) != 3 || !s.scenario[args[0]] || s.groupSize != "" {
		return at(x.Parent(), x.Pos(), "need a lane declaration on the scenario")
	}
	first := s.bound(args[1], -1)
	n := -1
	var column *cell
	if infer {
		n = s.bound(args[2], -1)
	} else {
		column = s.cells[args[2]]
		if column == nil || !column.array || column.offset != 0 || len(column.members) != cap(column.members) {
			return at(x.Parent(), x.Pos(), "need a full lane slice")
		}
		n = len(column.members)
	}
	if first < 0 || n < 2 || n > 64 || first > len(s.entries)-n {
		return at(x.Parent(), x.Pos(), "need 2..64 registered lanes")
	}
	if s.lanes == nil {
		s.lanes = &lanes{first: first, count: n, inferred: infer}
	} else if infer || s.lanes.inferred || s.lanes.first != first || s.lanes.count != n {
		return at(x.Parent(), x.Pos(), "incompatible lane ranges")
	}
	if column != nil {
		if slices.ContainsFunc(s.lanes.columns, func(v *cell) bool { return v.backing == column.backing }) {
			return at(x.Parent(), x.Pos(), "duplicate lane column")
		}
		s.lanes.columns = append(s.lanes.columns, column)
	}
	return nil
}

func (s *initializer) laneCall(x *ssa.Call, method types.Object) (bool, error) {
	if method == nil {
		return false, nil
	}
	switch method {
	case s.laneDeclaration:
		return true, s.declareLanes(x, false)
	case s.inferLanes:
		return true, s.declareLanes(x, true)
	}
	return false, nil
}

func (c *compiler) bindLanes(src *Source) {
	if c.lanes == nil {
		// Each Group registration has one closure and one set of
		// captures. An index or a channel delivery can distinguish
		// peers independently of the fields in their frames.
		if len(c.groups) > 0 && !c.usesIndex && len(c.ops) == 0 && len(c.rw.owners) == 0 {
			var columns []column
			if len(c.timers) > 0 {
				columns = append(columns, column{"timers", c.timerRow()})
			}
			for _, v := range c.shared {
				if v.locker != nil {
					columns = append(columns, column{v.field, types.Typ[types.Bool]})
				}
			}
			c.rowOrder(src, c.groups, columns)
			for _, g := range c.groups {
				src.Line("@st.BindLanes(&m,%d,%s-%d,nil,nil)", g.first, c.groupEnd(g), g.first)
			}
		}
		return
	}
	if len(c.lanes.pins) > 0 {
		src.Line("pinned:=func(w *@worldSSA)bool{for i:=range w.Actors {switch w.Actors[i].pc{")
		for _, pc := range c.lanes.pins {
			src.Line("case %d:return true", pc)
		}
		src.Line("}};return false}")
	}
	if c.lanes.exchange {
		var columns []column
		for _, v := range c.lanes.columns {
			if len(v.backing.columns) == 0 {
				columns = append(columns, column{v.field, v.member(0).typ})
				continue
			}
			for _, col := range v.backing.columns {
				columns = append(columns, column{col.field, col.typ.Underlying().(*types.Array).Elem()})
			}
		}
		c.rowOrder(src, []actorGroup{{c.lanes.first, c.lanes.first + c.lanes.count}}, columns)
	} else {
		src.Line("m.Canonical=func(w @worldSSA)@worldSSA{return w}")
		src.Line("m.Representative=func(w @worldSSA,id int)bool{return true}")
	}
	if len(c.ops) > 0 {
		src.Line("@st.BindLanes(&m,%d,%d,func(w @worldSSA,id int,add func(int,int,int)){@worldSSAtransferIDsSSA(w.Channels,id,add)},nil)", c.lanes.first, c.lanes.count)
	} else if len(c.lanes.pins) > 0 {
		src.Line("@st.BindLanes(&m,%d,%d,nil,pinned)", c.lanes.first, c.lanes.count)
	} else {
		src.Line("@st.BindLanes(&m,%d,%d,nil,nil)", c.lanes.first, c.lanes.count)
	}
}

// An interchangeable worker may use its identity only to address its
// own row. Preserve all positions if the proof cannot follow an alias,
// a helper or any other observer. Verification still tests the swaps.
func (c *compiler) planRows() {
	l := c.lanes
	if l == nil || len(c.deferred) > 0 {
		return
	}
	workers := c.entries[l.first : l.first+l.count]
	fn := workers[0].fn
	for _, e := range workers {
		if e.fn != fn {
			return
		}
	}
	for _, op := range c.ops {
		if op.selector != nil {
			return
		}
	}
	var index *ssa.FreeVar
	positions := map[*cell]bool{}
	for i, v := range fn.FreeVars {
		first := workers[0].captures[i]
		if slices.ContainsFunc(workers, func(e entry) bool { return e.captures[i] != first }) {
			if index != nil || !types.Identical(first.typ.Underlying(), types.Typ[types.Int]) {
				return
			}
			for id, e := range workers {
				if e.captures[i].input != "" {
					return
				}
				positions[e.captures[i]] = true
				k := e.captures[i].initial
				if k == nil && id != 0 || k != nil && nonnegative(k, -1) != id {
					return
				}
			}
			index = v
			continue
		}
		if slices.Contains(c.shared, first) && (scalar(first.typ) || c.mutex.typ != nil && types.Identical(first.typ, c.mutex.typ)) {
			continue
		}
		col := first.target
		if col == nil {
			return
		}
		if col.ch != nil || col.body.fn != nil || slices.Contains(l.columns, col) {
			continue
		}
		if !l.inferred || !col.array || col.offset != 0 || len(col.members) != l.count || cap(col.members) != len(col.backing.members) || l.count != len(col.backing.members) {
			return
		}
		if slices.ContainsFunc(l.columns, func(v *cell) bool { return v.backing == col.backing }) {
			return
		}
		l.columns = append(l.columns, col)
	}
	if len(l.columns) == 0 || l.inferred && index == nil {
		return
	}
	for id, e := range c.entries {
		if id >= l.first && id < l.first+l.count {
			continue
		}
		if e.fn == fn {
			return
		}
		if c.channelPeer(e, positions) {
			continue
		}
		if !c.rowObserver(e, positions) {
			return
		}
		l.sharedRows = true
	}
	// A check on a shared total cannot distinguish workers. A check
	// that captures a row, a column or a worker index can.
	for _, check := range c.checks {
		for _, v := range check.captures {
			if !slices.Contains(c.shared, v) || !scalar(v.typ) || positions[v] {
				return
			}
		}
	}
	indices := map[ssa.Value]bool{}
	peers := map[ssa.Value]bool{}
	addresses := map[*ssa.IndexAddr]*cell{}
	readers := map[*ssa.Call]bool{}
	for _, b := range fn.Blocks {
		for _, ins := range c.code(b) {
			if c.omit[ins] {
				continue
			}
			// A second reference, including a direct global access, could
			// observe or change the value used as the worker index.
			for _, p := range ins.Operands(nil) {
				if p != nil && positions[c.cells[*p]] {
					return
				}
			}
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.If, *ssa.Jump, *ssa.Phi, *ssa.Return, *ssa.Panic, *ssa.Convert, *ssa.ChangeType:
			case *ssa.Send, *ssa.Select:
				if c.comm[ins] == nil {
					return
				}
			case *ssa.Extract:
				tuple, ok := x.Tuple.(ssa.Instruction)
				if !ok || c.comm[tuple] == nil {
					return
				}
			case *ssa.BinOp:
				if v := otherRow(x); l.count == 2 && !c.memory && len(c.ops) == 0 && len(c.operandChecks) == 0 && indices[v] && !peers[v] {
					indices[x], peers[x] = true, true
				}
			case *ssa.MakeInterface:
				if c.concrete[x] == nil && !c.panicBox(x) {
					return
				}
			case *ssa.Alloc:
				if !c.localVariable(x) {
					return
				}
			case *ssa.FieldAddr:
				if c.localVariable(x.X) {
					continue
				}
				if addresses[rowIndex(x)] == nil {
					return
				}
			case *ssa.Call:
				if use := c.mutex.uses[x]; use.cell != nil {
					if x.Call.IsInvoke() || len(x.Call.Args) != 1 {
						return
					}
					if use.op != c.mutex.lock && use.op != c.mutex.unlock {
						return
					}
					if slices.Contains(c.shared, use.cell) {
						continue
					}
					field, ok := x.Call.Args[0].(*ssa.FieldAddr)
					if !ok {
						return
					}
					if addresses[rowIndex(field)] == nil {
						return
					}
					continue
				}
				if c.rowReader(x, indices) {
					readers[x] = true
					continue
				}
				target := x.Call.StaticCallee()
				if target == nil {
					return
				}
				switch target.Object() {
				case c.step, c.choose, c.named:
				case c.index:
					if l.first != 0 {
						return
					}
					indices[x] = true
				default:
					return
				}
			case *ssa.UnOp:
				if x.Op == token.MUL && index != nil && x.X == index {
					indices[x] = true
				}
			case *ssa.Store:
				if field, ok := x.Addr.(*ssa.FieldAddr); ok {
					if c.localVariable(field.X) {
						continue
					}
					if addresses[rowIndex(field)] != nil {
						continue
					}
				}
				if a, ok := x.Addr.(*ssa.IndexAddr); !ok || addresses[a] == nil {
					dst := c.cells[x.Addr]
					if dst == nil || !scalar(dst.typ) || !slices.Contains(c.shared, dst) {
						return
					}
				}
			case *ssa.IndexAddr:
				base := c.cells[x.X]
				if !slices.Contains(l.columns, base) || !indices[x.Index] || c.cells[x].array {
					return
				}
				addresses[x] = base
			default:
				return
			}
		}
	}
	for v := range indices {
		for _, use := range *v.Referrers() {
			if _, ok := use.(*ssa.DebugRef); ok {
				continue
			}
			if call, ok := use.(*ssa.Call); ok && readers[call] && !peers[v] {
				continue
			}
			if b, ok := use.(*ssa.BinOp); ok && peers[b] {
				continue
			}
			if a, ok := use.(*ssa.IndexAddr); !ok || addresses[a] == nil || a.Index != v {
				return
			}
		}
	}
	// Keep the full state while a saved peer pointer or index pins
	// the pair. Compute liveness before folding either expression.
	if len(peers) > 0 {
		l.sharedRows = true
		live := c.liveAcross()
		for _, g := range c.offers {
			for a := range addresses {
				if peers[a.Index] && (live[g.ins][a] || live[g.ins][a.Index]) {
					l.pins = append(l.pins, g.pc)
					break
				}
			}
		}
	}
	// Recompute the address from the actor position. Saving the old
	// offset across a choice would keep it after a row permutation.
	for a := range addresses {
		subscript := l.row("id")
		if peers[a.Index] {
			subscript = "1-" + subscript
		}
		c.cells[a].setRow(subscript)
		c.omit[a] = true
	}
	for v := range indices {
		c.omit[v.(ssa.Instruction)] = true
	}
	c.values = slices.DeleteFunc(c.values, func(v ssa.Value) bool {
		a, _ := v.(*ssa.IndexAddr)
		if indices[v] || addresses[a] != nil {
			delete(c.vars, v)
			return true
		}
		return false
	})
	// The index was the only varying capture. Drop its table and
	// restore direct fields for any scalars that shared that table.
	if index != nil {
		c.shared = slices.DeleteFunc(c.shared, func(v *cell) bool { return positions[v] })
		for i, v := range c.shared {
			if v.indexed {
				v.field = fmt.Sprintf("G%d", i)
				v.indexed = false
			}
		}
		c.tables = nil
	}
	l.indices = indices
	l.index = index
	l.exchange = true
}

func otherRow(x *ssa.BinOp) ssa.Value {
	if x.Op == token.SUB && nonnegative(x.X, -1) == 1 {
		return x.Y
	}
	if x.Op == token.XOR && nonnegative(x.Y, -1) == 1 {
		return x.X
	}
	return nil
}

// Frames and pending communications use actor IDs. Declared columns
// start at row zero even when other actors registered first.
func (l *lanes) row(id string) string {
	if l == nil || l.first == 0 {
		return id
	}
	return fmt.Sprintf("(%s-%d)", id, l.first)
}

func rowIndex(field *ssa.FieldAddr) *ssa.IndexAddr {
	for {
		switch x := field.X.(type) {
		case *ssa.FieldAddr:
			field = x
		case *ssa.IndexAddr:
			return x
		default:
			return nil
		}
	}
}

func (v *cell) setRow(subscript string) {
	if v.backing != nil {
		v.field = v.backing.field + "[" + subscript + "]"
		v.subscript = subscript
	}
	for _, field := range v.members {
		field.setRow(subscript)
	}
}

type column struct {
	field string
	typ   types.Type
}

// Compare and permute the same fields. A notification can distinguish
// otherwise equal waiters, so the ticket must travel with its frame.
func (c *compiler) rowOrder(src *Source, groups []actorGroup, columns []column) {
	src.Line("less:=func(w *@worldSSA,i,j int)bool{")
	for _, name := range slices.Sorted(maps.Keys(c.frame)) {
		c.less(src, "w.Actors[i]."+name, "w.Actors[j]."+name, c.frame[name], 0)
	}
	if len(c.ops) > 0 {
		c.less(src, "w.Channels.Wait[i]", "w.Channels.Wait[j]", c.pendingType(), 0)
	}
	i, j, id := c.lanes.row("i"), c.lanes.row("j"), c.lanes.row("id")
	for _, col := range columns {
		c.less(src, "w.Shared."+col.field+"["+i+"]", "w.Shared."+col.field+"["+j+"]", col.typ, 0)
	}
	src.Line("return false}")
	src.Line("m.Canonical=func(w @worldSSA)@worldSSA{")
	for _, g := range groups {
		src.Line("for k:=%d;k<%s;k++{for i:=k;i>%d&&less(&w,i,i-1);i--{", g.first+1, c.groupEnd(g), g.first)
		src.Line("w.Actors[i],w.Actors[i-1]=w.Actors[i-1],w.Actors[i]")
		if len(c.ops) > 0 {
			src.Line("{v:=&w.Channels.Wait;v[i],v[i-1]=v[i-1],v[i]}")
		}
		for _, col := range columns {
			src.Line("{v:=&w.Shared.%s;r:=%s;v[r],v[r-1]=v[r-1],v[r]}", col.field, i)
		}
		src.Line("}}")
	}
	src.Line("return w}")
	src.Line("m.Representative=func(w @worldSSA,id int)bool{")
	if c.lanes != nil && len(c.lanes.pins) > 0 {
		src.Line("if pinned(&w){return true}")
	}
	for _, g := range groups {
		src.Line("if id>=%d && id<%s {for i:=%d;i<id;i++{if w.Actors[i]!=w.Actors[id]{continue}", g.first, c.groupEnd(g), g.first)
		if len(c.ops) > 0 {
			src.Line("if w.Channels.Wait[i]!=w.Channels.Wait[id]{continue}")
		}
		for _, col := range columns {
			src.Line("if w.Shared.%s[%s]!=w.Shared.%s[%s]{continue}", col.field, i, col.field, id)
		}
		src.Line("return false}}")
	}
	src.Line("return true}")
}

func (c *compiler) less(src *Source, left, right string, t types.Type, depth int) {
	if t == c.instant {
		src.Line("if %s!=%s{return %s.Before(%s)}", left, right, left, right)
		return
	}
	switch t := t.Underlying().(type) {
	case *types.Struct:
		for f := range t.Fields() {
			c.less(src, left+"."+f.Name(), right+"."+f.Name(), f.Type(), depth+1)
		}
	case *types.Array:
		k := fmt.Sprintf("k%d", depth)
		src.Line("for %s:=range %s{", k, left)
		c.less(src, left+"["+k+"]", right+"["+k+"]", t.Elem(), depth+1)
		src.Line("}")
	case *types.Basic:
		if t.Kind() == types.Bool {
			src.Line("if %s!=%s{return !%s}", left, right, left)
		} else {
			src.Line("if %s!=%s{return %s<%s}", left, right, left, right)
		}
	default:
		panic("unsupported actor field")
	}
}

// A full slice expression can cap a prefix of a larger backing.
// Only split a column when the rows cover the entire array.
func (c *compiler) privateColumn(v *cell) bool {
	l := c.lanes
	if l == nil || !l.exchange || l.sharedRows || v == nil || !v.array || len(v.members) != l.count {
		return false
	}
	return slices.ContainsFunc(l.columns, func(col *cell) bool {
		return v.backing == col.backing || slices.Contains(col.backing.columns, v.backing)
	})
}

// An actor outside the group may send to the workers without
// distinguishing them. It must not access their records or IDs.
func (c *compiler) channelPeer(e entry, positions map[*cell]bool) bool {
	shared := func(v *cell) bool {
		return v != nil && !positions[v] && !v.indexed && scalar(v.typ) && slices.Contains(c.shared, v)
	}
	for _, v := range e.captures {
		if !shared(v) && (v.target == nil || v.target.ch == nil) {
			return false
		}
	}
	for _, b := range e.fn.Blocks {
		for _, ins := range c.code(b) {
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.Return, *ssa.Send, *ssa.BinOp:
			case *ssa.Store:
				if !shared(c.cells[x.Addr]) {
					return false
				}
			case *ssa.Call:
				if _, ch := c.channelBuiltin(x); ch == nil {
					return false
				}
			case *ssa.UnOp:
				if x.Op == token.ARROW && c.comm[x] != nil {
					continue
				}
				if x.Op != token.MUL || c.channel(x) == nil && !shared(c.cells[x.X]) {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

// TypedBlocks places these loads after a receive or choice. Only the worker
// itself can write its row. Reject a move past a possible local write.
func (c *compiler) stableRowRead(ins ssa.Instruction) bool {
	x, ok := ins.(*ssa.UnOp)
	if !ok || x.Op != token.MUL || !c.lanes.exchange || x.Parent() != c.entries[c.lanes.first].fn {
		return false
	}
	if v, free := x.X.(*ssa.FreeVar); free {
		return v == c.lanes.index || slices.Contains(c.lanes.columns, c.cells[x])
	}
	addr, ok := x.X.(*ssa.IndexAddr)
	if !ok || c.lanes.sharedRows || !c.omit[addr] || !c.readRecord(x) || c.moved[x] != nil {
		return false
	}
	code := c.code(x.Block())
	i := slices.Index(code, ins)
	if i < 0 {
		return false
	}
	original := x.Block().Instrs
	before := original[:slices.Index(original, ins)]
	for _, later := range code[:i] {
		if slices.Contains(before, later) {
			continue
		}
		switch op := later.(type) {
		case *ssa.DebugRef, *ssa.Alloc, *ssa.FieldAddr, *ssa.UnOp:
		case *ssa.Call:
			if !c.isChoice(op) {
				return false
			}
		default:
			return false
		}
	}
	return true
}
