package schedtest

import (
	"go/token"
	"go/types"
	"math/bits"
	"slices"

	"github.com/loov/schedtest/internal/modelruntime"
	"golang.org/x/tools/go/ssa"
)

// channel stores capacity, closed status and length before the FIFO contents.
// Address zero denotes a nil channel. The queue always starts at the first
// slot, so a receive shifts the rest in O(length). A ring buffer would
// avoid the shift, but equal contents at different offsets would stop
// merging unless the state key normalized them.
func (v *executor) channel(capacity int64, elem types.Type) int64 {
	if capacity < 0 || capacity > maxWords-3 {
		// runtime.makechan reserves the aligned hchan header even
		// when the buffer's byte count alone would fit.
		const header = (13*(bits.UintSize/8) + 8 + 7) &^ 7
		if makeOverflow(capacity, gcSizes.Sizeof(elem), header) {
			panic(plainPanic("makechan: size out of range"))
		}
		panic(modelruntime.Limitation("channel capacity exceeds model allocation limit"))
	}
	addr := v.backingStore(3+capacity, queueStorage, elem)
	v.Store(addr, capacity)
	return addr
}

// closeChannel marks the channel closed and rejects a nil or already closed
// channel.
func (v *executor) closeChannel(addr int64) {
	if addr == 0 {
		panic(plainPanic("close of nil channel"))
	}
	if v.Load(addr+1) != 0 {
		panic(plainPanic("close of closed channel"))
	}
	v.act()
	v.Store(addr+1, 1)
}

// endpoint holds the evaluated operands of one send or receive in a pending
// operation.
type endpoint struct {
	index       int
	addr, value int64
	send        bool
}

// transfer describes one way to complete a channel operation, including its
// peer for a rendezvous.
type transfer struct {
	op, other endpoint
	peer      *thread
}

// A suspended send or select needs only its operand registers. Reading
// those slots directly avoids expanding every frame on the actor's stack.
func (v *executor) operand(x ssa.Value) int64 {
	if v.t.frameID != 0 {
		f := v.t.top()
		if slot, ok := f.slots[x]; ok {
			return f.keep[f.pc].Read(f.regs, slot)
		}
	}
	return v.eval(x)
}

// endpoints reads the operands SSA evaluated before the select, including send
// values for cases that lose.
func (v *executor) endpoints(dst []endpoint) ([]endpoint, bool) {
	f := v.t.top()
	switch i := f.code[f.pc].(type) {
	case *ssa.Send:
		return append(dst, endpoint{addr: v.operand(i.Chan), send: true, value: v.operand(i.X)}), false
	case *ssa.UnOp:
		return append(dst, endpoint{addr: v.operand(i.X)}), false
	case *ssa.Select:
		for j, c := range i.States {
			e := endpoint{index: j, addr: v.operand(c.Chan), send: c.Dir == types.SendOnly}
			if e.send {
				e.value = v.operand(c.Send)
			}
			dst = append(dst, e)
		}
		return dst, !i.Blocking
	}
	panic(modelruntime.Limitation("internal error: expected channel operation"))
}

func (s *image) parked(t *thread) *executor {
	return &executor{image: s, t: t}
}

// immediate reports whether c can finish without a waiting partner.
func (v *executor) immediate(c endpoint) bool {
	if c.addr == 0 {
		return false
	}
	capacity, closed, n := v.Load(c.addr), v.Load(c.addr+1) != 0, v.Load(c.addr+2)
	return closed || c.send && n < capacity || !c.send && n > 0
}

// transfers lists the channel choices that can complete now, including a
// default if every case blocks or needs a parked partner. It appends to
// ready, and offer calls it for every parked actor, so callers pass a
// stack buffer.
//
// A partner parks in the same step as its earlier writes, but Go can
// preempt it between those writes and reaching the channel. A select with
// a default that sees the writes can therefore still find no partner.
func (v *executor) transfers(ready []transfer) []transfer {
	var buf, peerBuf [4]endpoint
	cases, hasDefault := v.endpoints(buf[:0])
	immediate := false
	for _, c := range cases {
		if c.addr == 0 {
			continue
		}
		if v.immediate(c) {
			ready = append(ready, transfer{op: c})
			immediate = true
		}
		// On an open channel, a reader can already be waiting only
		// on an empty buffer, and a writer only on a full one.
		n := v.Load(c.addr + 2)
		if v.Load(c.addr+1) == 0 && (c.send && n == 0 || !c.send && n == v.Load(c.addr)) {
			for j := range v.actors {
				t := &v.actors[j]
				if t.variants != communication || t == v.t {
					continue
				}
				peers, nonblocking := v.parked(t).endpoints(peerBuf[:0])
				// A select with a ready case or default never queues a
				// waiter. It can still initiate a transfer.
				if nonblocking || slices.ContainsFunc(peers, v.immediate) {
					continue
				}
				for _, other := range peers {
					if other.addr == c.addr && other.send != c.send {
						ready = append(ready, transfer{op: c, other: other, peer: t})
					}
				}
			}
		}
	}
	if !immediate && hasDefault {
		ready = append(ready, transfer{op: endpoint{index: -1}})
	}
	return ready
}

// delivered writes the receive result or selected case into the suspended
// frame.
func (v *executor) delivered(c endpoint, x int64, ok bool) {
	f := v.t.top()
	dst := f.ops[f.pc].dst
	switch i := f.code[f.pc].(type) {
	case *ssa.UnOp:
		if i.CommaOk {
			x = v.pack(x, boolWord(ok))
		}
		f.regs[dst] = x
	case *ssa.Select:
		result := []int64{int64(c.index), boolWord(ok && !c.send && c.index >= 0)}
		for j, st := range i.States {
			if st.Dir == types.RecvOnly {
				result = append(result, boolWord(j == c.index)*x)
			}
		}
		f.regs[dst] = v.pack(result...)
	}
	f.pc++
}

// communicate offers a channel operation and completes the chosen transfer on
// resume.
func (v *executor) communicate() bool {
	if v.mode != inSetup && v.park("channel", communication) {
		if v.tracking != nil {
			v.tracking.Probe = true
		}
		return true
	}
	var buf [4]transfer
	ready := v.transfers(buf[:0])
	if len(ready) == 0 {
		panic("blocked channel operation in setup")
	}
	if len(ready) > 1 && v.mode == inSetup {
		panic(modelruntime.Limitation("select with multiple ready cases in setup"))
	}
	r := ready[v.variant]
	c := r.op
	if r.peer != nil {
		if v.log != nil {
			for id := range v.actors {
				if &v.actors[id] == r.peer {
					v.log.resume(id, v.log.last[id])
					break
				}
			}
		}
		// Commit both PCs atomically. The partner resumes at its next
		// instruction and can no longer match another select.
		x := c.value
		if !c.send {
			x = r.other.value
			if n := v.Load(c.addr + 2); n != 0 {
				// Take the oldest value and refill from the parked sender.
				x = v.dequeue(c.addr, n, x)
			}
		}
		*r.peer = r.peer.clone()
		peer := executor{image: v.image, t: r.peer}
		peer.delivered(r.other, x, true)
		r.peer.gate, r.peer.variants = "handoff", delivered
		v.delivered(c, x, true)
		return false
	}
	a := c.addr
	var x int64
	ok := false
	if a != 0 {
		n := v.Load(a + 2)
		if c.send {
			if v.Load(a+1) != 0 {
				panic(plainPanic("send on closed channel"))
			}
			v.Store(a+3+n, c.value)
			v.Store(a+2, n+1)
		} else if n > 0 {
			x, ok = v.dequeue(a, n, 0), true
			v.Store(a+2, n-1)
		} else {
			// Nobody can tell that a closed channel had a receiver,
			// and it stays closed however late the receive runs.
			v.acted = false
		}
	}
	v.delivered(c, x, ok)
	return false
}

// dequeue takes the head and fills the last slot with tail.
func (v *executor) dequeue(a, n, tail int64) int64 {
	x := v.Load(a + 3)
	for j := int64(1); j < n; j++ {
		v.Store(a+2+j, v.Load(a+3+j))
	}
	v.Store(a+2+n, tail)
	return x
}

// channelOp recognizes sends, receives and selects that can suspend the
// caller.
func channelOp(i ssa.Instruction) bool {
	switch x := i.(type) {
	case *ssa.Send, *ssa.Select:
		return true
	case *ssa.UnOp:
		return x.Op == token.ARROW
	}
	return false
}
