package compiler

import (
	_ "embed"
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

type channel struct {
	bindings       []*channel
	caller         *ssa.Function
	initial        int
	dynamic        bool
	closes, closed bool
	id, bound      int
	elem           types.Type
}

type endpoint struct {
	ch   *channel
	send ssa.Value
	slot int
}

type communication struct {
	site      ssa.Instruction
	selector  *channel
	row       int
	id        int
	endpoints []endpoint
	fallback  bool
}

func signal(t types.Type) bool {
	s, ok := types.Unalias(t).(*types.Struct)
	return ok && s.NumFields() == 0
}

func (s *initializer) makeChannel(x *ssa.MakeChan) bool {
	n := s.bound(x.Size, -1)
	elem := x.Type().Underlying().(*types.Chan).Elem()
	if n > 4096 || !(wordScalar(elem) || signal(elem)) || s.cells[x] != nil {
		return false
	}
	ch := &channel{id: len(s.channels), bound: n, elem: elem}
	if n < 0 {
		size := s.operand(x.Size)
		if s.inputType == "" || size == "" || s.known(x.Size) != nil {
			return false
		}
		ch.bound, ch.dynamic = caseCapacity, true
		s.dynamicBuffer = true
		// Validate the full integer before narrowing to the reserved byte.
		s.initCode = append(s.initCode,
			Fragment(`if uint64(%s)>%d{return 0,@fmt.Errorf("%%s: channel capacity %%d outside 0..%d",%q,%s)}`,
				size, ch.bound, ch.bound, instructionSite(x), size),
			fmt.Sprintf("w.Channels.Ch%d.Cap=uint8(%s)", ch.id, size))
	}
	s.channels = append(s.channels, ch)
	s.cells[x] = &cell{typ: x.Type(), ch: ch}
	return true
}

func (ch *channel) capacity(base string) string {
	if ch.dynamic {
		return fmt.Sprintf("int(%s.Ch%d.Cap)", base, ch.id)
	}
	return fmt.Sprint(ch.bound)
}

func (c *compiler) channel(v ssa.Value) *channel {
	if cell := c.cells[v]; cell != nil {
		return cell.ch
	}
	if k, ok := v.(*ssa.Const); ok && k.IsNil() {
		if t, ok := k.Type().Underlying().(*types.Chan); ok && (wordScalar(t.Elem()) || signal(t.Elem())) {
			return &channel{id: -1, elem: t.Elem()}
		}
	}
	return nil
}

func (c *compiler) communicate(ins ssa.Instruction) error {
	if c.observers[ins.Parent()] {
		return at(ins.Parent(), ins.Pos(), "communication in scenario check")
	}
	op := &communication{site: ins}
	add := func(v, send ssa.Value) { op.endpoints = append(op.endpoints, endpoint{ch: c.channel(v), send: send}) }
	switch x := ins.(type) {
	case *ssa.Select:
		op.fallback = !x.Blocking
		for _, state := range x.States {
			add(state.Chan, state.Send)
		}
	case *ssa.Send:
		add(x.Chan, x.X)
	case *ssa.UnOp:
		add(x.X, nil)
		if !x.CommaOk && !signal(x.Type()) {
			c.variable(x)
		}
	}
	if len(op.endpoints) > 65535 {
		return at(ins.Parent(), ins.Pos(), "too many communications or cases")
	}
	sends := 0
	for i, e := range op.endpoints {
		if e.ch == nil {
			return at(ins.Parent(), ins.Pos(), "need a fixed channel")
		}
		if e.send != nil {
			op.endpoints[i].slot = sends
			sends++
		}
	}
	c.ops = append(c.ops, op)
	c.comm[ins] = op
	c.pause(ins, "channel", 1)
	return nil
}

func (c *compiler) channelFields() {
	for _, ch := range c.channels {
		c.line("Ch%d struct{Data [%d]uint64; N uint32; Closed bool; Cap uint8; pad [2]byte}", ch.id, ch.bound)
	}
	if len(c.ops) > 0 {
		c.line("Wait [%d]%spendingSSA", len(c.entries), c.world)
	}
}

func (c *compiler) channelCode() {
	if len(c.ops) == 0 {
		return
	}
	c.line("%s", channelDeclarations(c.world, c.world+"Channels"))
	c.line("var %soperationsSSA=[...]%soperationSSA{{},", c.world, c.world)
	for _, op := range c.ops {
		c.line("{fallback:%t,cases:[]%sendpointSSA{", op.fallback, c.world)
		for _, e := range op.endpoints {
			ch := e.ch
			if ch.bindings != nil {
				ch = ch.bindings[op.row]
			}
			c.line("{%d,%t,%d},", ch.id, e.send != nil, e.slot)
		}
		c.line("}},")
	}
	c.line("}")
	c.line("type %spendingSSA %s", c.world, c.pendingType())
	c.line("func %sbufferAtSSA(s *%sChannels,id int)%sbufferSSA{switch id{", c.world, c.world, c.world)
	for _, ch := range c.channels {
		c.line("case %[1]d:return %[2]sbufferSSA{s.Ch%[1]d.Data[:],%[3]s,&s.Ch%[1]d.N,s.Ch%[1]d.Closed}", ch.id, c.world, ch.capacity("s"))
	}
	c.line("};panic(\"invalid channel\")}")
}

func (c *compiler) park(op *communication) {
	if ch := op.selector; ch != nil && ch.caller != nil {
		c.line("switch s.callers[depth-1]{")
		for i, call := range c.calls[ch.caller] {
			c.line("case %d:w.Channels.Wait[id]=%spendingSSA{op:%d}", c.pc[call], c.world, op.id+i)
		}
		c.line("default:panic(\"invalid channel caller\")}")
	} else if ch != nil {
		c.line("w.Channels.Wait[id]=%spendingSSA{op:uint16(%d+id)}", c.world, op.id)
	} else {
		c.line("w.Channels.Wait[id]=%spendingSSA{op:%d}", c.world, op.id)
	}
	for _, e := range op.endpoints {
		if e.send == nil || signal(e.ch.elem) {
			continue
		}
		t := e.ch.elem.Underlying()
		if types.Identical(t.Underlying(), types.Typ[types.Bool]) {
			c.line("if %s{w.Channels.Wait[id].values[%d]=1}", c.expr(e.send), e.slot)
		} else {
			c.line("w.Channels.Wait[id].values[%d]=%sbitsSSA(%s(%s))", e.slot, c.world, t, c.expr(e.send))
		}
	}
}

func received(t types.Type) string {
	if types.Identical(t.Underlying(), types.Typ[types.Bool]) {
		return "r.value!=0"
	}
	return fmt.Sprintf("%s(r.value)", t.Underlying())
}

// Project the tuple at the transfer, so a later suspension need
// only keep the individual results that are still live.
func (c *compiler) transfer(ins ssa.Instruction) {
	c.checkSend(ins)
	c.line("{")
	if len(c.gaps) > 0 {
		c.line("handoff:=w.Channels.Wait[id].done")
	}
	c.line("r:=%stransferStepSSA(&w.Channels,id,variant);_=r", c.world)
	c.afterTransfer(ins)
	if v, ok := ins.(ssa.Value); ok {
		sel, selecting := ins.(*ssa.Select)
		for _, result := range results(v) {
			dst := c.vars[result]
			if dst == "_" || signal(result.Type()) {
				continue
			}
			x, tuple := result.(*ssa.Extract)
			switch {
			case tuple && x.Index == 1:
				c.line("%s=r.ok", dst)
			case !selecting:
				c.line("%s=%s", dst, received(result.Type()))
			case x.Index == 0:
				c.line("%s=r.index", dst)
			default:
				slot := 2
				for i, st := range sel.States {
					if st.Dir == types.RecvOnly {
						if slot == x.Index {
							c.line("%s=%s;if r.index==%d{%s=%s}", dst, zeroValue(result.Type()), i, dst, received(result.Type()))
							break
						}
						slot++
					}
				}
			}
		}
	}
	c.line("}")
}

func (c *compiler) channelBuiltin(x *ssa.Call) (types.Object, *channel) {
	op, ok := x.Call.Value.(*ssa.Builtin)
	if !ok || len(x.Call.Args) != 1 {
		return nil, nil
	}
	ch := c.channel(x.Call.Args[0])
	if ch != nil && (op.Object() == types.Universe.Lookup("close") || op.Object() == types.Universe.Lookup("len") || op.Object() == types.Universe.Lookup("cap")) {
		return op.Object(), ch
	}
	return nil, nil
}

func (c *compiler) channelResult(x *ssa.Call) bool {
	op, ch := c.channelBuiltin(x)
	if ch == nil {
		return false
	}
	if op == types.Universe.Lookup("close") {
		if ch.id < 0 {
			c.channelPanic(x, "close of nil channel")
			return true
		}
		c.line("if w.Channels.Ch%d.Closed{", ch.id)
		c.channelPanic(x, "close of closed channel")
		c.line("};w.Channels.Ch%d.Closed=true;acted=true", ch.id)
		return true
	}
	if ch.bindings != nil {
		c.line("switch id{")
		for id, actual := range ch.bindings {
			c.line("case %d:", id)
			c.channelSize(x, op, actual)
		}
		c.line("}")
	} else {
		c.channelSize(x, op, ch)
	}
	return true
}

func (c *compiler) channelSize(x *ssa.Call, op types.Object, ch *channel) {
	if ch.id < 0 || op == types.Universe.Lookup("cap") {
		c.line("%s=%s", c.vars[x], ch.capacity("w.Channels"))
	} else {
		c.line("%s=int(w.Channels.Ch%d.N)", c.vars[x], ch.id)
		if len(c.gaps) > 0 && !c.observers[x.Parent()] {
			c.line("acted=true")
		}
	}
}

func communicationOp(ins ssa.Instruction) bool {
	switch x := ins.(type) {
	case *ssa.Select, *ssa.Send:
		return true
	case *ssa.UnOp:
		return x.Op == token.ARROW
	}
	return false
}

// A close starts a new step only after an earlier observable operation.
// A completed handoff resumes the peer in a fresh step. A receive on
// an empty closed channel has no effect that another actor can see.
func (c *compiler) afterTransfer(ins ssa.Instruction) {
	if len(c.gaps) == 0 {
		return
	}
	acted := "acted"
	if c.cleanup(ins.Parent()) {
		acted = "*acted"
	}
	c.line("%s=!handoff", acted)
	for i, e := range c.comm[ins].endpoints {
		if e.send == nil {
			c.line("if r.index==%d && !r.ok{%s=false}", i, acted)
		}
	}
}

func (ch *channel) canClose() bool {
	return ch.closes || slices.ContainsFunc(ch.bindings, func(v *channel) bool { return v.closes })
}

func (c *compiler) checkSend(ins ssa.Instruction) {
	for i, e := range c.comm[ins].endpoints {
		if e.send == nil || !e.ch.canClose() {
			continue
		}
		c.line("if !w.Channels.Wait[id].done && %sbufferAtSSA(&w.Channels,%soperationsSSA[w.Channels.Wait[id].op].cases[%d].field).closed{", c.world, c.world, i)
		c.line("if t,_:=%stransfersSSA(&w.Channels,id,variant);t.index==%d{", c.world, i)
		c.line("w.Channels.Wait[id]=%spendingSSA{}", c.world)
		c.channelPanic(ins, "send on closed channel")
		c.line("}}")
	}
}

func (c *compiler) channelPanic(ins ssa.Instruction, reason string) {
	c.fail(channelFault(ins, reason))
}

func channelFault(ins ssa.Instruction, reason string) fault {
	return fault{panicType: "runtime.plainError", text: AssertionPrefix(ins.Parent(), ins.Pos()) + reason}
}

func (s *initializer) initialSend(x *ssa.Send) bool {
	ch := s.channel(x.Chan)
	if ch == nil || ch.closed || ch.initial >= ch.bound {
		return false
	}
	if ch.dynamic {
		s.initCode = append(s.initCode,
			Fragment(`if %s<=%d{return 0,@fmt.Errorf("%%s: setup send would block",%q)}`,
				ch.capacity("w.Channels"), ch.initial, instructionSite(x)))
	}
	if !signal(ch.elem) {
		value := s.operand(x.X)
		if value == "" {
			return false
		}
		dst := fmt.Sprintf("w.Channels.Ch%d.Data[%d]", ch.id, ch.initial)
		if types.Identical(ch.elem.Underlying(), types.Typ[types.Bool]) {
			s.initCode = append(s.initCode, "if "+value+"{"+dst+"=1}")
		} else {
			// Convert a typed variable so a negative literal wraps as a word.
			temp := s.local(ch.elem)
			s.initCode = append(s.initCode, temp+"="+value, dst+"=uint64("+temp+")")
		}
	}
	ch.initial++
	return true
}

func (c *compiler) setupChannels() {
	for _, ch := range c.channels {
		if ch.closed {
			c.line("w.Channels.Ch%d.Closed=true", ch.id)
		}
		if ch.initial != 0 {
			c.line("w.Channels.Ch%d.N=%d", ch.id, ch.initial)
		}
	}
}

// Mark a channel parameter that needs a selector. Resolve it once
// the complete set of call sites is known.
func (c *compiler) bindChannel(p *ssa.Parameter, old, next *channel) bool {
	if old == next {
		return true
	}
	if next.bindings != nil || old.id < 0 || next.id < 0 {
		return false
	}
	if c.channelParams[p] != nil {
		return true
	}
	fn := p.Parent()
	if len(fn.Blocks) == 0 || old.bindings != nil {
		return false
	}
	if _, scanned := c.blocks[fn.Blocks[0]]; scanned {
		return false
	}
	if c.channelParams == nil {
		c.channelParams = map[*ssa.Parameter]*channel{}
	}
	ch := &channel{elem: old.elem, bindings: make([]*channel, len(c.entries))}
	c.channelParams[p] = ch
	c.cells[p] = &cell{typ: p.Type(), ch: ch}
	return true
}

// Walk back through the completed call graph. If two paths from the
// same actor can supply different channels, the actor ID is insufficient.
func (c *compiler) resolveChannels() error {
	for p, ch := range c.channelParams {
		fn := p.Parent()
		index := slices.Index(fn.Params, p)
		var fallback *channel
		var actuals []*channel
		ambiguous := false
		for _, call := range c.calls[fn] {
			actual := c.channel(c.arguments(call)[index])
			if actual == nil || actual.bindings != nil || actual.id < 0 {
				return at(call.Parent(), call.Pos(), "need a direct channel argument")
			}
			actuals = append(actuals, actual)
			fallback = actual
			seen := map[*ssa.Function]bool{}
			var visit func(*ssa.Function)
			visit = func(f *ssa.Function) {
				if seen[f] {
					return
				}
				seen[f] = true
				for _, caller := range c.calls[f] {
					visit(caller.Parent())
				}
			}
			visit(call.Parent())
			for id, e := range c.entries {
				if !seen[e.fn] {
					continue
				}
				if prior := ch.bindings[id]; prior != nil && prior != actual {
					ambiguous = true
				}
				ch.bindings[id] = actual
			}
		}
		if ambiguous {
			// A direct operation can use the current frame's return PC.
			// A forwarded channel would need that caller's PC as well.
			for _, user := range *p.Referrers() {
				if _, debug := user.(*ssa.DebugRef); !debug && !communicationOp(user) {
					return at(fn, user.Pos(), "need a direct operation on a channel selected by the caller")
				}
			}
			ch.caller, ch.bindings = fn, actuals
			continue
		}
		// Unreachable rows still need a valid operation table entry.
		for i, v := range ch.bindings {
			if v == nil {
				ch.bindings[i] = fallback
			}
		}
	}

	// Give each operation a contiguous range in the runtime table.
	// All variable endpoints in a select must use the same selector.
	ops := c.ops
	c.ops = nil
	for _, op := range ops {
		n := 1
		for _, e := range op.endpoints {
			if e.ch.bindings == nil {
				continue
			}
			if op.selector != nil && op.selector.caller != e.ch.caller {
				return at(op.site.Parent(), op.site.Pos(), "need a single channel selector")
			}
			op.selector = e.ch
			n = len(e.ch.bindings)
		}
		op.id = len(c.ops) + 1
		if len(c.ops)+n > 65535 || len(op.endpoints)*n > 65535 {
			return at(op.site.Parent(), op.site.Pos(), "too many channel bindings")
		}
		for i := range n {
			row := *op
			row.row = i
			c.ops = append(c.ops, &row)
		}
	}
	return nil
}

func (c *compiler) pendingType() types.Type {
	count := 1
	for _, op := range c.ops {
		for _, e := range op.endpoints {
			count = max(count, e.slot+1)
		}
	}
	var fields []*types.Var
	add := func(name string, t types.Type) {
		fields = append(fields, types.NewField(token.NoPos, nil, name, t, false))
	}
	add("op", types.Typ[types.Uint16])
	add("index", types.Typ[types.Uint16])
	add("done", types.Typ[types.Bool])
	add("ok", types.Typ[types.Bool])
	add("pad", types.NewArray(types.Typ[types.Uint8], 2))
	add("values", types.NewArray(types.Typ[types.Uint64], int64(count)))
	return types.NewStruct(fields, nil)
}

func (c *compiler) bindChannelHistory(src *Source) {
	if len(c.channels) != 1 || len(c.ops) == 0 || len(c.shared) > 0 || c.clock || len(c.checks) > 0 || c.lanes != nil {
		return
	}
	ch := c.channels[0]
	if ch.closes || ch.closed {
		return
	}
	for _, op := range c.ops {
		if op.fallback || len(op.endpoints) != 1 || op.endpoints[0].ch != ch {
			return
		}
	}
	emitChannelHistory(src, c.world, "&s.Channels")
}

//go:embed channel.tmpl
var channelRuntime string

// channelDeclarations binds the transfer helpers to the record containing
// the channel buffers and parked operands.
func channelDeclarations(prefix, world string) string {
	return strings.NewReplacer("@worldSSA", world, "@", prefix).Replace(channelRuntime)
}

// caseCapacity bounds case-dependent buffers in a comparable snapshot.
// Charge the whole reservation against the layout budget even when
// the caller supplies zero for a rendezvous channel.
const caseCapacity = 64

// emitChannelHistory reads the same pending operation and transfer as
// Resume. The caller must prove that a single channel accounts for
// all communication and that each wait has just one endpoint.
func emitChannelHistory(src *Source, prefix, buffers string) {
	src.Line(`@st.BindChannelHistory(&m,func(s *@worldSSA,c @st.Choice)@st.ChannelStep{
		w:=%[2]s
		p:=w.Wait[c.Actor]
		if p.op==0 || p.done {return @st.ChannelStep{}}
		op:=%[1]soperationsSSA[p.op].cases[0]
		b:=%[1]sbufferAtSSA(w,op.field)
		peer:=-1
		if c.Variant>=0 {
			t,_:=%[1]stransfersSSA(w,c.Actor,c.Variant)
			peer=t.peer
		}
		return @st.ChannelStep{Active:true,Send:op.send,Peer:peer,Len:int(*b.n),Cap:b.capacity}
	})`, prefix, buffers)
}
