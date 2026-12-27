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
}

type endpoint struct {
	ch   *channel
	send ssa.Value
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
	b.channels = map[ssa.Value]*channel{}
	b.comm = map[ssa.Instruction]*communication{}
	for _, ins := range b.code {
		var cases []endpoint
		switch x := ins.(type) {
		case *ssa.Store:
			if id, ok := b.captures[x.Addr]; ok && e.channels[id] != nil {
				fail(b.fn, x, "reassigned channel")
			}
		case *ssa.Send:
			cases = []endpoint{{b.channelAt(x, x.Chan), x.X}}
		case *ssa.UnOp:
			if x.Op == token.ARROW {
				if x.CommaOk {
					fail(b.fn, x, "tuple receive")
				}
				cases = []endpoint{{b.channelAt(x, x.X), nil}}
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
			op := &communication{id: len(e.ops) + 1, cases: cases}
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
	maxCases := 1
	e.line("var operationsSSA=[...]operationSSA{{},")
	for _, op := range e.ops {
		maxCases = max(maxCases, len(op.cases))
		e.line("{fallback:%t,cases:[]endpointSSA{", op.fallback)
		for _, c := range op.cases {
			e.line("{%d,%t},", c.ch.id, c.send != nil)
		}
		e.line("}},")
	}
	e.line("}")
	e.line("type pendingSSA struct{op,index uint16;done,ok bool;values [%d]uint64}", maxCases)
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
	for i, c := range op.cases {
		if c.send != nil {
			fn := fmt.Sprintf("bitsSSA[%s]", c.ch.elem)
			if c.ch.elem.(*types.Basic).Info()&types.IsBoolean != 0 {
				fn = "boolBitsSSA"
			}
			e.line("s.Wait[c.Actor].values[%d]=%s(%s)", i, fn, arg(c.send))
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
	if x, ok := ins.(*ssa.UnOp); ok {
		e.line("%s=%s", arg(x), channelValue(x.Type(), call+".value"))
	} else {
		e.line(call)
	}
}
