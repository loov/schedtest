package compiler

import (
	_ "embed"
	"fmt"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/ssa"
)

//go:embed channel.tmpl
var channelRuntime string

var channelTemplate = pattern(channelRuntime)

// ChannelRuntime binds the transfer helpers to the record containing
// the channel buffers and parked operands.
func ChannelRuntime(prefix, world string) string {
	return strings.NewReplacer("@worldSSA", world, "@", prefix).Replace(channelRuntime)
}

type channel struct {
	id, bound       int
	size            *caseValue
	elem            types.Type
	sends           int
	closes          bool
	initial         []string
	closedInitially bool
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

func (b *body) gapAfterSelect(ins ssa.Instruction) {
	if b.selectGaps == nil {
		b.selectGaps = map[ssa.Instruction]bool{}
	}
	b.selectGaps[ins] = true
}

func (op *communication) receiveOrDefault() bool {
	if !op.fallback {
		return false
	}
	for _, c := range op.cases {
		if c.send != nil {
			return false
		}
	}
	return true
}

func signal(t types.Type) bool {
	s, ok := types.Unalias(t).(*types.Struct)
	return ok && s.NumFields() == 0
}

// A signal has just one possible value. Keep the transfer and ok bit,
// but neither registers nor buffer slots need to store its payload.
func signalReceive(v ssa.Value) bool {
	switch x := v.(type) {
	case *ssa.UnOp:
		return x.Op == token.ARROW && signal(x.Type())
	case *ssa.Extract:
		return channelTuple(x.Tuple) && signal(x.Type())
	}
	return false
}

func (ch *channel) words() int {
	if signal(ch.elem) {
		return 0
	}
	return ch.bound
}

// CaseCapacity bounds case-dependent buffers in a comparable snapshot.
// Charge the whole reservation against the layout budget even when
// the caller supplies zero for a rendezvous channel.
const CaseCapacity = 64

func channelBound(x *ssa.MakeChan) (int, bool) {
	if _, ok := x.Size.(*caseValue); ok {
		return CaseCapacity, true
	}
	n, ok := staticIndex(x.Size)
	return n, ok && n <= 1<<16
}

// Evaluate the size at make, before any subsequent setup stores.
// Check even a wide unsigned input before narrowing to the saved byte.
func (s *setup) channelSize(x *ssa.MakeChan, size *caseValue) {
	if !integer(size.typ) {
		fail(s.root, x, "need an integer channel capacity")
	}
	s.printf = true
	v := s.local(x, types.Typ[types.Uint8])
	s.initCode = append(s.initCode,
		Fragment(`if uint64(%s)>%d {return m,@fmt.Errorf("%%s: channel capacity %%d outside 0..%d",%q,%s)}`, size.expr, CaseCapacity, CaseCapacity, site(s.root, x.Pos()), size.expr),
		fmt.Sprintf("%s=uint8(%s)", v.expr, size.expr))
	x.Size = v
}

func (ch *channel) capacity() string {
	if ch.size != nil {
		return fmt.Sprintf("int(s.W%d.Cap)", ch.id)
	}
	return fmt.Sprint(ch.bound)
}

func channelElement(elem types.Type) bool {
	b, basic := elem.(*types.Basic)
	return signal(elem) || basic && b.Info()&(types.IsBoolean|types.IsInteger) != 0
}

// Reserve the queue at make. Several variables may name it, including
// send-only and receive-only parameters in separate setup helpers.
func (s *setup) makeChannel(x *ssa.MakeChan) {
	t, ok := x.Type().(*types.Chan)
	if !ok {
		fail(s.root, x, "named channel")
	}
	bound, ok := channelBound(x)
	if !ok || !channelElement(t.Elem()) {
		fail(s.root, x, "need bounded integer, boolean or empty struct channel")
	}
	size, _ := x.Size.(*caseValue)
	ch := &channel{id: len(s.types), bound: bound, size: size, elem: t.Elem()}
	s.types = append(s.types, t)
	s.channels[ch.id] = ch
	s.made[x] = ch
}

func (s *setup) initChannel(x *ssa.Store) {
	cell, ok := x.Addr.(*ssa.Alloc)
	_, bound := s.fields[x.Addr]
	ch := s.setupChannel(x.Val)
	if !ok || bound || ch == nil {
		fail(s.root, x, "need a single assignment of a known channel per setup cell")
	}
	s.fields[cell] = ch.id
}

func (b *body) channelAt(ins ssa.Instruction, v ssa.Value) *channel {
	ch := b.channels[v]
	if ch == nil {
		fail(b.fn, ins, "need a channel captured from setup")
	}
	return ch
}

// planChannels rejects actor stores to the cell.
func (s *setup) setupChannel(v ssa.Value) *channel {
	switch x := v.(type) {
	case *ssa.MakeChan:
		return s.made[x]
	case *ssa.ChangeType:
		return s.setupChannel(x.X)
	}
	if load, ok := v.(*ssa.UnOp); ok && load.Op == token.MUL {
		if id, ok := s.fields[load.X]; ok {
			return s.channels[id]
		}
	}
	return nil
}

// No actor can drain the buffer until setup returns. Check each send
// against the capacity saved at make, before evaluating later setup.
func (s *setup) prefill(at *ssa.Send, dst, v ssa.Value) {
	ch := s.setupChannel(dst)
	if ch == nil || ch.closes || len(ch.initial) >= ch.bound {
		fail(s.root, at, "setup send needs an open channel with buffer space")
	}
	if ch.size != nil {
		s.initCode = append(s.initCode, Fragment(`if %s<=%d {return m,@fmt.Errorf("%%s: setup send would block",%q)}`, ch.size.expr, len(ch.initial), site(s.root, at.Pos())))
	}
	var value string
	if !signal(ch.elem) {
		value = s.expr(at, v)
		if _, ok := v.(*caseValue); ok {
			local := s.local(at, ch.elem)
			s.initCode = append(s.initCode, local.expr+"="+value)
			value = local.expr
		}
	}
	ch.initial = append(ch.initial, value)
}

// The final field numbers are only known after planning lanes.
func (e *emitter) initialChannel(ch *channel) {
	if ch.size != nil {
		e.line("m.Initial.W%d.Cap=%s", ch.id, ch.size.expr)
	}
	if ch.closedInitially {
		e.line("m.Initial.W%d.Closed=true", ch.id)
	}
	if len(ch.initial) > 0 {
		e.line("m.Initial.W%d.N=%d", ch.id, len(ch.initial))
		if !signal(ch.elem) {
			for i, value := range ch.initial {
				e.line("m.Initial.W%d.Data[%d]=%s(%s)", ch.id, i, ch.encoder(), value)
			}
		}
	}
}

func (ch *channel) encoder() string {
	if ch.elem.(*types.Basic).Info()&types.IsBoolean != 0 {
		return pattern("@boolBitsSSA")
	}
	return Fragment("@bitsSSA[%s]", ch.elem)
}

func channelBuiltin(call *ssa.CallCommon) bool {
	fn, ok := call.Value.(*ssa.Builtin)
	if !ok || len(call.Args) != 1 {
		return false
	}
	if _, ok := call.Args[0].Type().(*types.Chan); !ok {
		return false
	}
	switch fn.Object() {
	case types.Universe.Lookup("close"), types.Universe.Lookup("cap"), types.Universe.Lookup("len"):
		return true
	}
	return false
}

func (e *emitter) planChannels(b *body) {
	b.builtins = map[ssa.Instruction]*channel{}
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
		case *ssa.ChangeType:
			if _, ok := x.Type().(*types.Chan); ok {
				b.channels[x] = b.channelAt(x, x.X)
			}
		case *ssa.Defer:
			if fn, ok := x.Call.Value.(*ssa.Builtin); ok && fn.Object() == types.Universe.Lookup("close") {
				b.builtins[x] = b.channelAt(x, x.Call.Args[0])
			}
		case *ssa.Call:
			if b.results[x] != nil {
				continue
			}
			if len(x.Call.Args) == 1 {
				if ch := b.channels[x.Call.Args[0]]; ch != nil {
					switch builtin(x) {
					case "len", "cap", "close":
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
				// Keep disabled cases in the dispatch table so case indices,
				// receive slots and send operand evaluation stay in SSA order.
				var ch *channel
				if c, ok := state.Chan.(*ssa.Const); ok && c.IsNil() {
					elem := c.Type().Underlying().(*types.Chan).Elem()
					if !channelElement(elem) {
						fail(b.fn, x, "unsupported nil channel element")
					}
					ch = &channel{id: -1, elem: elem}
				} else {
					ch = b.channelAt(x, state.Chan)
				}
				cases = append(cases, endpoint{ch: ch, send: state.Send})
			}
			fallback = !x.Blocking
			if x.Blocking {
				b.checkSelect(x)
			}
		case *ssa.Send:
			cases = []endpoint{{ch: b.channelAt(x, x.Chan), send: x.X}}
		case *ssa.UnOp:
			if x.Op == token.ARROW && b.timer[x] == nil {
				cases = []endpoint{{ch: b.channelAt(x, x.X)}}
			} else if id, ok := b.captures[x.X]; ok && e.channels[id] != nil && x.Op == token.MUL {
				b.channels[x] = e.channels[id]
			}
		}
		if cases != nil {
			e.channelOp(b, ins, cases, fallback)
		}
	}
}

func (e *emitter) channelOp(b *body, ins ssa.Instruction, cases []endpoint, fallback bool) {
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

// A select may have only nil cases and no allocated channels.
func (e *emitter) hasChannels() bool {
	return len(e.channels) > 0 || len(e.ops) > 0
}

func (e *emitter) channelCode() {
	if !e.hasChannels() {
		return
	}
	e.code = append(e.code, channelTemplate...)
	// Only sends need saved operands. A completed receive reuses slot zero.
	maxSends := 1
	e.line("var @operationsSSA=[...]@operationSSA{{},")
	for _, op := range e.ops {
		e.line("{fallback:%t,cases:[]@endpointSSA{", op.fallback)
		for _, c := range op.cases {
			maxSends = max(maxSends, c.slot+1)
			e.line("{%d,%t,%d},", c.ch.id, c.send != nil, c.slot)
		}
		e.line("}},")
	}
	e.line("}")
	e.line("type @pendingSSA struct{op,index uint16;done,ok bool;values [%d]uint64}", maxSends)
	e.line("func @bufferAtSSA(s *@worldSSA,id int)@bufferSSA{switch id{")
	for id := range e.types {
		if ch := e.channels[id]; ch != nil {
			e.line("case %d:return @bufferSSA{s.W%d.Data[:],%s,&s.W%d.N,s.W%d.Closed}", id, id, ch.capacity(), id, id)
		}
	}
	e.line("};panic(\"invalid channel\")}")
}

func (e *emitter) parkChannel(op *communication, arg func(ssa.Value) string) {
	e.line("s.Wait[c.Actor]=@pendingSSA{op:%d}", op.id)
	for _, c := range op.cases {
		if c.send != nil && !signal(c.ch.elem) {
			e.line("s.Wait[c.Actor].values[%d]=%s(%s)", c.slot, c.ch.encoder(), arg(c.send))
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
	call := pattern("@transferStepSSA(s,c.Actor,c.Variant)")
	if b, ok := ins.(ssa.Value); ok && channelTuple(b) {
		e.line("%s=%s", arg(b), call)
	} else if x, ok := ins.(*ssa.UnOp); ok && !signalReceive(x) {
		e.line("%s=%s", arg(x), channelValue(x.Type(), call+".value"))
	} else {
		e.line("%s", call)
	}
}

// A deferred close captures the channel at registration but must
// follow the last send at execution. Check the expanded call order,
// including helper exits and deferred unlocks.
func (b *body) planCloses(tryLocks bool) {
	if len(b.builtins) == 0 {
		return
	}
	for _, ins := range b.code {
		ch := b.builtins[ins]
		if ch == nil {
			continue
		}
		if call, direct := ins.(*ssa.Call); direct && builtin(call) != "close" {
			continue
		}
		if ch.closes || b.closeGate != nil || !(b.singleClose(ins, ch) || b.closeAfterAccess(ins, ch, tryLocks)) {
			fail(b.fn, ins, "need one closer after all sends in the same actor")
		}
		ch.closes = true
	}
}

// Count all sends through this close against all sends seen so far.
// planChannels rejects senders in subsequent actors. An unlock always
// acts, but a send resumed by handoff need not. Keep these paths apart.
func (b *body) singleClose(call ssa.Instruction, ch *channel) bool {
	n := len(b.code)
	if b.end-b.first != 1 || len(b.blocks) != 1 || n < 2 || b.code[n-2] != call {
		return false
	}
	switch b.code[n-1].(type) {
	case *ssa.Return, *ssa.Panic:
	default:
		return false
	}
	sends := 0
	locks, released, accessed := false, false, false
	for _, ins := range b.code[:n-2] {
		if op := b.mutex[ins]; op != nil {
			if op.try || op.mode != plainLock || sends > 0 {
				return false
			}
			locks, released = true, op.release
			continue
		}
		switch x := ins.(type) {
		case *ssa.DebugRef:
		case *ssa.UnOp, *ssa.ChangeType:
			// A channel read can itself require a gap. A completed
			// handoff bypasses it only if no later read intervenes.
			if _, ok := b.memory[ins]; ok {
				accessed = true
			}
			if b.channels[x.(ssa.Value)] != ch {
				return false
			}
		case *ssa.Send:
			if locks || b.channels[x.Chan] != ch {
				return false
			}
			sends++
		case *ssa.Store:
			if !locks || !scalar(x.Val.Type()) {
				return false
			}
		default:
			return false
		}
	}
	if sends != ch.sends || locks && !released {
		return false
	}
	if sends > 0 || released || accessed {
		b.closeGate = call
	}
	return true
}

// Every path to close must agree on whether to pause first. A plain
// load can stay in the current step, while a resumed SharedMemory
// access or atomic operation always acts. A handoff or a second
// closer would require different scheduling or panic handling.
func (b *body) closeAfterAccess(call ssa.Instruction, ch *channel, tryLocks bool) bool {
	if ch.sends != 0 || b.end-b.first != 1 || len(b.loops) != 0 {
		return false
	}
	acted := map[*ssa.BasicBlock]activity{}
	for _, block := range b.blocks {
		var active activity
		if len(block.Preds) == 0 {
			active = quietStep
		}
		for _, pred := range block.Preds {
			active |= acted[pred]
		}
		for _, ins := range block.Instrs {
			if _, memory := b.memory[ins]; memory {
				active = actedStep
				continue
			}
			// Inlined results copy a value. The operations producing
			// it already appear in the expanded blocks.
			if v, ok := ins.(ssa.Value); b.omit[ins] || b.assertions[ins] != nil || ok && b.results[v] != nil {
				continue
			}
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.If, *ssa.Jump, *ssa.BinOp, *ssa.MakeInterface, *ssa.Panic, *ssa.Return:
			case *ssa.UnOp:
				if x.Op == token.ARROW {
					return false
				}
			case *ssa.Select:
				if comm := b.comm[x]; comm == nil || !comm.receiveOrDefault() {
					return false
				}
				active = selectedStep
			case *ssa.Extract:
				if !channelTuple(x.Tuple) {
					return false
				}
			case *ssa.Call, *ssa.Defer:
				if x == call {
					// Blocks are in reverse postorder and there are no
					// back edges. Later instructions cannot affect this gap.
					if active == selectedStep {
						b.closeGate = call
						b.gapAfterSelect(call)
						return true
					}
					if active == actedStep {
						b.closeGate = call
					}
					return active == quietStep || active == actedStep
				}
				if c, ok := ins.(*ssa.Call); ok && b.builtins[ins] != nil {
					switch builtin(c) {
					case "len":
						active = actedStep
						continue
					case "cap":
						continue
					}
				}
				lock, cond := b.mutex[ins], b.cond[ins]
				switch {
				case b.atomic[ins] != nil:
					active = actedStep
				case lock != nil && !lock.try && lock.mode == plainLock:
					active = quietStep
					if lock.release || tryLocks {
						active = actedStep
					}
				case cond != nil && (cond.kind == condSignal || cond.kind == condBroadcast):
					active = actedStep
				default:
					return false
				}
			default:
				return false
			}
		}
		acted[block] = active
	}
	return false
}

// SSA ends a blocking select with a panic if all index tests fail.
// Prove that the false edges reaching this block rule out every case.
// A user panic in a case body must still be evaluated.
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
			b.impossible[b.entry[block]] = true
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
	if signalReceive(x) {
		return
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

// A transfer can inspect every parked peer. With one channel all those
// readiness checks read the same length. Leave causes untracked when
// other memory, a select, or another channel could affect the result.
func (e *emitter) bindChannelHistory() {
	if len(e.types) != 1 || e.channels[0] == nil || e.channels[0].closes || len(e.ops) == 0 || len(e.checks) != 0 || e.lanes != nil {
		return
	}
	for _, b := range e.groups {
		for _, block := range b.fn.Blocks {
			for _, ins := range block.Instrs {
				switch x := ins.(type) {
				case *ssa.DebugRef, *ssa.BinOp, *ssa.Convert, *ssa.If, *ssa.Jump, *ssa.Phi, *ssa.Return, *ssa.Panic, *ssa.MakeInterface, *ssa.Send, *ssa.Extract:
				case *ssa.UnOp:
					if x.Op == token.MUL && b.channels[x] == nil {
						return
					}
				case *ssa.Call:
					if !b.actorMethod(x, "Step") && !b.actorMethod(x, "Choose") && !b.actorMethod(x, "Index") {
						return
					}
				default:
					return
				}
			}
		}
	}
	EmitChannelHistory(&e.code, slot, "s")
}

// EmitChannelHistory reads the same pending operation and transfer as
// Resume. The caller must prove that a single channel accounts for
// all communication and that each wait has just one endpoint.
func EmitChannelHistory(src *Source, prefix, buffers string) {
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
