package typed

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

type channel struct {
	initial        []uint64
	closes, closed bool
	id, capacity   int
	elem           types.Type
}

type endpoint struct {
	ch   *channel
	send ssa.Value
	slot int
}

type communication struct {
	id        int
	endpoints []endpoint
	fallback  bool
}

func signal(t types.Type) bool {
	s, ok := types.Unalias(t).(*types.Struct)
	return ok && s.NumFields() == 0
}

func (c *compiler) makeChannel(x *ssa.MakeChan) bool {
	n := c.bound(x.Size, -1)
	elem := x.Type().Underlying().(*types.Chan).Elem()
	if n < 0 || n > 4096 || !(wordScalar(elem) || signal(elem)) || c.cells[x] != nil {
		return false
	}
	ch := &channel{id: len(c.channels), capacity: n, elem: elem}
	c.channels = append(c.channels, ch)
	c.cells[x] = &cell{typ: x.Type(), ch: ch}
	return true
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
	op := &communication{id: len(c.ops) + 1}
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
	if op.id > 65535 || len(op.endpoints) > 65535 {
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
		c.line("Ch%d struct{Data [%d]uint64; N uint32; Closed bool; pad [3]byte}", ch.id, ch.capacity)
	}
	if len(c.ops) > 0 {
		c.line("Wait [%d]%spendingSSA", len(c.entries), c.world)
	}
}

func (c *compiler) channelCode() {
	if len(c.ops) == 0 {
		return
	}
	c.line("%s", fixed.ChannelRuntime(c.world, c.world+"Channels"))
	count := 1
	c.line("var %soperationsSSA=[...]%soperationSSA{{},", c.world, c.world)
	for _, op := range c.ops {
		c.line("{fallback:%t,cases:[]%sendpointSSA{", op.fallback, c.world)
		for _, e := range op.endpoints {
			c.line("{%d,%t,%d},", e.ch.id, e.send != nil, e.slot)
			count = max(count, e.slot+1)
		}
		c.line("}},")
	}
	c.line("}")
	c.line("type %spendingSSA struct{op,index uint16;done,ok bool;pad [2]byte;values [%d]uint64}", c.world, count)
	c.line("func %sbufferAtSSA(s *%sChannels,id int)%sbufferSSA{switch id{", c.world, c.world, c.world)
	for _, ch := range c.channels {
		c.line("case %[1]d:return %[2]sbufferSSA{s.Ch%[1]d.Data[:],%[3]d,&s.Ch%[1]d.N,s.Ch%[1]d.Closed}", ch.id, c.world, ch.capacity)
	}
	c.line("};panic(\"invalid channel\")}")
}

func (c *compiler) park(op *communication) {
	c.line("w.Channels.Wait[id]=%spendingSSA{op:%d}", c.world, op.id)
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
	if ch.id < 0 || op == types.Universe.Lookup("cap") {
		c.line("%s=%d", c.vars[x], ch.capacity)
	} else {
		c.line("%s=int(w.Channels.Ch%d.N)", c.vars[x], ch.id)
		if len(c.gaps) > 0 && !c.observers[x.Parent()] {
			c.line("acted=true")
		}
	}
	return true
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
	c.line("acted=!handoff")
	for i, e := range c.comm[ins].endpoints {
		if e.send == nil {
			c.line("if r.index==%d && !r.ok{acted=false}", i)
		}
	}
}

func (c *compiler) checkSend(ins ssa.Instruction) {
	for i, e := range c.comm[ins].endpoints {
		if e.send == nil || !e.ch.closes {
			continue
		}
		c.line("if !w.Channels.Wait[id].done && w.Channels.Ch%d.Closed{", e.ch.id)
		c.line("if t,_:=%stransfersSSA(&w.Channels,id,variant);t.index==%d{", c.world, i)
		c.line("w.Channels.Wait[id]=%spendingSSA{}", c.world)
		c.channelPanic(ins, "send on closed channel")
		c.line("}}")
	}
}

func (c *compiler) channelPanic(ins ssa.Instruction, reason string) {
	c.fail(fault{panicType: "runtime.plainError", text: fixed.AssertionPrefix(ins.Parent(), ins.Pos()) + reason})
}

func (c *compiler) initialSend(x *ssa.Send) bool {
	ch := c.channel(x.Chan)
	if ch == nil || ch.closed || len(ch.initial) >= ch.capacity {
		return false
	}
	var bits uint64
	if !signal(ch.elem) {
		k := c.known(x.X)
		if k == nil {
			return false
		}
		switch k.Value.Kind() {
		case constant.Bool:
			if constant.BoolVal(k.Value) {
				bits = 1
			}
		case constant.Int:
			if v, ok := constant.Int64Val(k.Value); ok {
				bits = uint64(v)
			} else {
				bits, _ = constant.Uint64Val(k.Value)
			}
		default:
			return false
		}
	}
	ch.initial = append(ch.initial, bits)
	return true
}

func (c *compiler) setupChannels() {
	for _, ch := range c.channels {
		if ch.closed {
			c.line("w.Channels.Ch%d.Closed=true", ch.id)
		}
		if len(ch.initial) != 0 {
			c.line("w.Channels.Ch%d.N=%d", ch.id, len(ch.initial))
			for i, v := range ch.initial {
				c.line("w.Channels.Ch%d.Data[%d]=%d", ch.id, i, v)
			}
		}
	}
}
