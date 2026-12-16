package schedtest

// ChannelSlot is one actor's registration or completed handoff in a
// generated channel. Case numbers and FIFO positions start at one.
type ChannelSlot[Elem comparable] struct {
	Rank, Case         int
	Send, Done, Failed bool
	Value              Elem
}

// ChannelView borrows the storage of a single generated operation.
// Only the backing arrays and counters enter the state key.
type ChannelView[Elem comparable] struct {
	Buffer []Elem
	N      *int
	Closed *bool
	Slots  []ChannelSlot[Elem]
}

// Park queues actor id and its select branch behind the current waiters. For a
// send, v is the pending value.
func (c ChannelView[Elem]) Park(id, branch int, send bool, v Elem) {
	rank := 1
	for _, s := range c.Slots {
		if s.Rank != 0 {
			rank++
		}
	}
	c.Slots[id] = ChannelSlot[Elem]{Rank: rank, Case: branch, Send: send, Value: v}
}

// Cancel removes the actor's registration and closes the gap in the FIFO
// ranks.
func (c ChannelView[Elem]) Cancel(id int) {
	rank := c.Slots[id].Rank
	if rank == 0 {
		return
	}
	c.Slots[id] = ChannelSlot[Elem]{}
	for i, s := range c.Slots {
		if s.Rank > rank {
			c.Slots[i].Rank--
		}
	}
}

// first returns the oldest waiting sender or receiver, or -1 if none matches.
func (c ChannelView[Elem]) first(send bool) int {
	best := -1
	for i, s := range c.Slots {
		if s.Rank != 0 && s.Send == send && (best < 0 || s.Rank < c.Slots[best].Rank) {
			best = i
		}
	}
	return best
}

// CanSend reports whether a send can proceed, including a send that will panic
// on a closed channel.
func (c ChannelView[Elem]) CanSend() bool {
	return *c.Closed || *c.N < len(c.Buffer) || c.first(false) >= 0
}

// CanReceive reports whether a value, a waiting sender or a closed channel
// makes a receive ready.
func (c ChannelView[Elem]) CanReceive() bool { return *c.Closed || *c.N > 0 || c.first(true) >= 0 }

// complete cancels the actor's other registrations before saving the selected
// handoff.
func (c ChannelView[Elem]) complete(id int, v Elem, failed bool, cancel func(int)) {
	slot := c.Slots[id]
	cancel(id)
	c.Slots[id] = ChannelSlot[Elem]{Case: slot.Case, Done: true, Value: v, Failed: failed}
}

// Take consumes a completed handoff. It panics if the handoff is missing or
// the send failed on close.
func (c ChannelView[Elem]) Take(id int) Elem {
	s := c.Slots[id]
	if !s.Done {
		panic("missing handoff")
	}
	if s.Failed {
		panic("send on closed channel")
	}
	c.Slots[id] = ChannelSlot[Elem]{}
	return s.Value
}

// Send hands v to the oldest receiver or appends it to the buffer. Call only
// when CanSend reports true.
func (c ChannelView[Elem]) Send(v Elem, cancel func(int)) {
	if *c.Closed {
		panic("send on closed channel")
	}
	if id := c.first(false); id >= 0 {
		c.complete(id, v, false, cancel)
		return
	}
	c.Buffer[*c.N] = v
	*c.N++
}

// Receive takes the oldest value and fills the freed slot from a waiting
// sender. Call only when CanReceive reports true.
func (c ChannelView[Elem]) Receive(cancel func(int)) Elem {
	var zero, out Elem
	if *c.N > 0 {
		out = c.Buffer[0]
		*c.N--
		copy(c.Buffer[:*c.N], c.Buffer[1:*c.N+1])
		c.Buffer[*c.N] = zero
	}
	if id := c.first(true); id >= 0 {
		v := c.Slots[id].Value
		c.complete(id, zero, false, cancel)
		if len(c.Buffer) == 0 {
			return v
		}
		c.Buffer[*c.N] = v
		*c.N++
	}
	return out
}

// Close wakes waiting receivers with the zero value and marks waiting sends as
// failed. Closing twice panics.
func (c ChannelView[Elem]) Close(cancel func(int)) {
	if *c.Closed {
		panic("close of closed channel")
	}
	*c.Closed = true
	var zero Elem
	for id, s := range c.Slots {
		if s.Rank > 0 {
			c.complete(id, zero, s.Send, cancel)
		}
	}
}
