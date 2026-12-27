package ssac

import (
	_ "embed"
	"fmt"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

//go:embed channel.tmpl
var channelRuntime string

type channel struct {
	id, capacity int
	elem         types.Type
	sends        int
	closes       bool
}

type endpoint struct {
	ch   *channel
	send ssa.Value
	slot int
}

type communication struct {
	id       int
	cases    []endpoint
	fallback bool
}

func (e *emitter) initChannel(x *ssa.Store) {
	id, ok := e.fields[x.Addr]
	makeChan, fresh := x.Val.(*ssa.MakeChan)
	if !ok || !fresh || e.channels[id] != nil {
		fail(e.root, x, "need one fresh channel per setup cell")
	}
	capacity, ok := staticIndex(makeChan.Size)
	elem := makeChan.Type().(*types.Chan).Elem()
	b, basic := elem.(*types.Basic)
	if !ok || capacity > 1<<16 || !basic || b.Info()&(types.IsBoolean|types.IsInteger) == 0 {
		fail(e.root, makeChan, "need bounded integer or boolean channel")
	}
	if e.channelInit[makeChan] {
		fail(e.root, x, "aliased channel initializer")
	}
	e.channelInit[makeChan] = true
	e.channels[id] = &channel{id: id, capacity: capacity, elem: elem}
}

func (b *body) channelAt(ins ssa.Instruction, v ssa.Value) *channel {
	ch := b.channels[v]
	if ch == nil {
		fail(b.fn, ins, "need a channel captured from setup")
	}
	return ch
}

func (e *emitter) planChannels(b *body) {
	b.builtins = map[*ssa.Call]*channel{}
	b.impossible = map[*ssa.BasicBlock]bool{}
	b.channels = map[ssa.Value]*channel{}
	b.comm = map[ssa.Instruction]*communication{}
	for _, ins := range b.code {
		var cases []endpoint
		fallback := false
		switch x := ins.(type) {
		case *ssa.Store:
			if id, ok := b.captures[x.Addr]; ok && e.channels[id] != nil {
				fail(b.fn, x, "reassigned channel")
			}
		case *ssa.Call:
			if len(x.Call.Args) == 1 {
				if ch := b.channels[x.Call.Args[0]]; ch != nil {
					switch builtin(x) {
					case "len", "cap":
					case "close":
						if ch.closes || !b.singleClose(x, ch) {
							fail(b.fn, x, "need one closer after all sends in the same actor")
						}
						ch.closes = true
					default:
						fail(b.fn, x, "unsupported channel call")
					}
					b.builtins[x] = ch
				}
			}
		case *ssa.Select:
			if len(x.States) == 0 {
				fail(b.fn, x, "empty select")
			}
			for _, state := range x.States {
				cases = append(cases, endpoint{ch: b.channelAt(x, state.Chan), send: state.Send})
			}
			fallback = !x.Blocking
			if x.Blocking {
				b.checkSelect(x)
			}
		case *ssa.Send:
			cases = []endpoint{{ch: b.channelAt(x, x.Chan), send: x.X}}
		case *ssa.UnOp:
			if x.Op == token.ARROW {
				cases = []endpoint{{ch: b.channelAt(x, x.X)}}
			} else if id, ok := b.captures[x.X]; ok && e.channels[id] != nil && x.Op == token.MUL {
				b.channels[x] = e.channels[id]
			}
		}
		if cases != nil {
			if len(e.ops) >= 65535 || len(cases) > 65535 {
				fail(b.fn, ins, "too many channel operations or cases")
			}
			if b.end == 0 {
				fail(b.fn, ins, "communication in invariant")
			}
			sends := 0
			for i, c := range cases {
				if c.send != nil {
					if c.ch.closes {
						fail(b.fn, ins, "send on channel with closer")
					}
					c.ch.sends++
					cases[i].slot = sends
					sends++
				}
			}
			op := &communication{id: len(e.ops) + 1, cases: cases, fallback: fallback}
			b.comm[ins] = op
			e.ops = append(e.ops, op)
		}
	}
}

func (e *emitter) channelCode() {
	if len(e.channels) == 0 {
		return
	}
	e.line("%s", channelRuntime)
	// Only sends need saved operands. A completed receive reuses slot zero.
	maxSends := 1
	e.line("var operationsSSA=[...]operationSSA{{},")
	for _, op := range e.ops {
		e.line("{fallback:%t,cases:[]endpointSSA{", op.fallback)
		for _, c := range op.cases {
			maxSends = max(maxSends, c.slot+1)
			e.line("{%d,%t,%d},", c.ch.id, c.send != nil, c.slot)
		}
		e.line("}},")
	}
	e.line("}")
	e.line("type pendingSSA struct{op,index uint16;done,ok bool;values [%d]uint64}", maxSends)
	e.line("func bufferAtSSA(s *worldSSA,id int)bufferSSA{switch id{")
	for id := range e.types {
		if e.channels[id] != nil {
			e.line("case %d:return bufferSSA{s.W%d.Data[:],&s.W%d.N,s.W%d.Closed}", id, id, id, id)
		}
	}
	e.line("};panic(\"invalid channel\")}")
	e.line("func terminalSSA(s *worldSSA)error{")
	for _, b := range e.groups {
		e.line("for i:=range s.Actors%s {if s.Actors%s[i].PC>=0{return st.Deadlock(i+%d)}}", b.suffix, b.suffix, b.first)
	}
	e.line("return nil}")
}

func (e *emitter) parkChannel(op *communication, arg func(ssa.Value) string) {
	e.line("s.Wait[c.Actor]=pendingSSA{op:%d}", op.id)
	for _, c := range op.cases {
		if c.send != nil {
			fn := fmt.Sprintf("bitsSSA[%s]", c.ch.elem)
			if c.ch.elem.(*types.Basic).Info()&types.IsBoolean != 0 {
				fn = "boolBitsSSA"
			}
			e.line("s.Wait[c.Actor].values[%d]=%s(%s)", c.slot, fn, arg(c.send))
		}
	}
}

func channelValue(t types.Type, word string) string {
	if t.(*types.Basic).Info()&types.IsBoolean != 0 {
		return word + "!=0"
	}
	return fmt.Sprintf("%s(%s)", t, word)
}

func (e *emitter) resumeChannel(ins ssa.Instruction, arg func(ssa.Value) string) {
	const call = "transferStepSSA(s,c.Actor,c.Variant)"
	if b, ok := ins.(ssa.Value); ok && channelTuple(b) {
		e.line("%s=%s", arg(b), call)
	} else if x, ok := ins.(*ssa.UnOp); ok {
		e.line("%s=%s", arg(x), channelValue(x.Type(), call+".value"))
	} else {
		e.line(call)
	}
}

// Allow one straight-line producer to close its own channel after
// sending. Count its sends against all sends seen so far. Once the
// close is registered, planChannels rejects any later sender.
func (b *body) singleClose(call *ssa.Call, ch *channel) bool {
	if b.end-b.first != 1 {
		return false
	}
	sends := 0
	for _, ins := range b.code {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Return:
		case *ssa.UnOp:
			if b.channels[x] == nil {
				return false
			}
		case *ssa.Send:
			if b.channels[x.Chan] != ch {
				return false
			}
			sends++
		case *ssa.Call:
			if x != call {
				return false
			}
		default:
			return false
		}
	}
	if sends != ch.sends {
		return false
	}
	if sends > 0 {
		b.afterSend = call
	}
	return true
}

// SSA ends a blocking select with a panic if all index tests fail.
// Prove that the false edges reaching this block rule out every case.
// A user panic in a case body must still fail compilation.
func (b *body) checkSelect(x *ssa.Select) {
	block := x.Block()
	for i := range x.States {
		mismatch := func() { fail(b.fn, x, "unsupported blocking select dispatch") }
		branch, ok := block.Instrs[len(block.Instrs)-1].(*ssa.If)
		if !ok {
			mismatch()
		}
		cmp, ok := branch.Cond.(*ssa.BinOp)
		if !ok || cmp.Op != token.EQL {
			mismatch()
		}
		index, ok := cmp.X.(*ssa.Extract)
		n, constant := staticIndex(cmp.Y)
		if !ok || index.Tuple != x || index.Index != 0 || !constant || n != i {
			mismatch()
		}
		block = block.Succs[1]
		if len(block.Preds) != 1 {
			mismatch()
		}
	}
	if len(block.Instrs) == 2 {
		box, ok := block.Instrs[0].(*ssa.MakeInterface)
		trap, panics := block.Instrs[1].(*ssa.Panic)
		if ok && panics && trap.X == box {
			b.impossible[block] = true
			return
		}
	}
	fail(b.fn, x, "unsupported blocking select tail")
}

func channelTuple(v ssa.Value) bool {
	switch x := v.(type) {
	case *ssa.Select:
		return true
	case *ssa.UnOp:
		return x.Op == token.ARROW && x.CommaOk
	}
	return false
}

func (e *emitter) channelExtract(b *body, x *ssa.Extract, arg func(ssa.Value) string) {
	if !channelTuple(x.Tuple) {
		fail(b.fn, x, "expected channel result")
	}
	dst, src := arg(x), arg(x.Tuple)
	if x.Index == 1 {
		e.line("%s=%s.ok", dst, src)
		return
	}
	if sel, ok := x.Tuple.(*ssa.Select); ok {
		if x.Index == 0 {
			e.line("%s=%s.index", dst, src)
			return
		}
		// Receive results follow the index and ok bit. Sends have no slot.
		slot := 2
		for i, c := range sel.States {
			if c.Dir == types.RecvOnly {
				if x.Index == slot {
					e.line("if %s.index==%d{%s=%s}", src, i, dst, channelValue(x.Type(), src+".value"))
					return
				}
				slot++
			}
		}
		fail(b.fn, x, "missing receive case")
	}
	e.line("%s=%s", dst, channelValue(x.Type(), src+".value"))
}
