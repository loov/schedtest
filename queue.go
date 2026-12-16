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

func (c ChannelView[Elem]) Park(id, branch int, send bool, v Elem) {
	rank := 1
	for _, s := range c.Slots {
		if s.Rank != 0 {
			rank++
		}
	}
	c.Slots[id] = ChannelSlot[Elem]{Rank: rank, Case: branch, Send: send, Value: v}
}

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

func (c ChannelView[Elem]) first(send bool) int {
	best := -1
	for i, s := range c.Slots {
		if s.Rank != 0 && s.Send == send && (best < 0 || s.Rank < c.Slots[best].Rank) {
			best = i
		}
	}
	return best
}

func (c ChannelView[Elem]) CanSend() bool {
	return *c.Closed || *c.N < len(c.Buffer) || c.first(false) >= 0
}

func (c ChannelView[Elem]) CanReceive() bool { return *c.Closed || *c.N > 0 || c.first(true) >= 0 }

func (c ChannelView[Elem]) complete(id int, v Elem, failed bool, cancel func(int)) {
	slot := c.Slots[id]
	cancel(id)
	c.Slots[id] = ChannelSlot[Elem]{Case: slot.Case, Done: true, Value: v, Failed: failed}
}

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
