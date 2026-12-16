package schedtest

import (
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// The first three words hold capacity, closed and length. Values follow
// in FIFO order. Zero remains the nil channel.
func (v *Executor) channel(capacity int64, elem types.Type) int64 {
	if capacity < 0 || capacity > maxWords-3 {
		panic("invalid channel capacity")
	}
	addr := v.backingStore(3+capacity, queueStorage, elem)
	v.Store(addr, capacity)
	return addr
}

func (v *Executor) closeChannel(addr int64) {
	if addr == 0 {
		panic("close of nil channel")
	}
	if v.Load(addr+1) != 0 {
		panic("close of closed channel")
	}
	v.Store(addr+1, 1)
}

type endpoint struct {
	index       int
	addr, value int64
	send        bool
}

type transfer struct {
	op, other endpoint
	peer      *thread
}

// SSA has already evaluated every operand, including sends on cases
// that lose the select. Read the saved operands without rerunning them.
func (v *Executor) endpoints() ([]endpoint, bool) {
	f := v.t.top()
	switch i := f.code[f.pc].(type) {
	case *ssa.Send:
		return []endpoint{{addr: v.eval(i.Chan), send: true, value: v.eval(i.X)}}, false
	case *ssa.UnOp:
		return []endpoint{{addr: v.eval(i.X)}}, false
	case *ssa.Select:
		cases := make([]endpoint, len(i.States))
		for j, c := range i.States {
			cases[j] = endpoint{index: j, addr: v.eval(c.Chan), send: c.Dir == types.SendOnly}
			if cases[j].send {
				cases[j].value = v.eval(c.Send)
			}
		}
		return cases, !i.Blocking
	}
	panic("expected channel operation")
}

func (s *image) parked(t *thread) *Executor {
	original := t
	if t.frameID != 0 {
		local := t.clone()
		t = &local
	}
	return &Executor{image: s, t: t, origin: original}
}

func (v *Executor) transfers() []transfer {
	var ready []transfer
	cases, hasDefault := v.endpoints()
	for _, c := range cases {
		if c.addr == 0 {
			continue
		}
		capacity, closed, n := v.Load(c.addr), v.Load(c.addr+1) != 0, v.Load(c.addr+2)
		if closed || c.send && n < capacity || !c.send && n > 0 {
			ready = append(ready, transfer{op: c})
		} else if capacity == 0 {
			for j := range v.actors {
				t := &v.actors[j]
				if t.variants != communication || t == v.origin || t == v.t {
					continue
				}
				peers, nonblocking := v.parked(t).endpoints()
				// A select with a default never queues a waiter. It
				// can initiate a transfer, but cannot be its partner.
				if nonblocking {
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
	if len(ready) == 0 && hasDefault {
		ready = append(ready, transfer{op: endpoint{index: -1}})
	}
	return ready
}

func (v *Executor) delivered(c endpoint, x int64, ok bool) {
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

func (v *Executor) communicate() bool {
	if !v.setup && v.park("channel", communication) {
		if v.tracking != nil {
			cases, _ := v.endpoints()
			for _, c := range cases {
				if c.addr != 0 && v.load(c.addr) == 0 {
					v.tracking.Probe = true
				}
			}
		}
		return true
	}
	ready := v.transfers()
	if len(ready) == 0 {
		panic("blocked channel operation in setup")
	}
	r := ready[v.variant]
	c := r.op
	if r.peer != nil {
		if v.log != nil {
			for id := range v.actors {
				if &v.actors[id] == r.peer {
					v.log.after(v.log.last[id])
					v.log.wake(id)
					break
				}
			}
		}
		// Commit both PCs atomically. The partner resumes at its next
		// instruction and can no longer match another select.
		x := c.value
		if !c.send {
			x = r.other.value
		}
		*r.peer = r.peer.clone()
		peer := Executor{image: v.image, t: r.peer}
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
				panic("send on closed channel")
			}
			v.Store(a+3+n, c.value)
			v.Store(a+2, n+1)
		} else if n > 0 {
			x, ok = v.Load(a+3), true
			for j := int64(1); j < n; j++ {
				v.Store(a+2+j, v.Load(a+3+j))
			}
			v.Store(a+2+n, 0)
			v.Store(a+2, n-1)
		}
	}
	v.delivered(c, x, ok)
	return false
}

func channelOp(i ssa.Instruction) bool {
	switch x := i.(type) {
	case *ssa.Send, *ssa.Select:
		return true
	case *ssa.UnOp:
		return x.Op == token.ARROW
	}
	return false
}
