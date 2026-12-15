package schedtest

// ChannelSlot is one actor's registration or completed handoff in a
// generated channel. Case numbers and FIFO positions start at one.
type ChannelSlot[T comparable] struct {
	Rank, Case         int
	Send, Done, Failed bool
	Value              T
}

// ChannelView borrows the storage of a single generated operation.
// Only the backing arrays and counters enter the state key.
type ChannelView[T comparable] struct {
	Buffer []T
	N      *int
	Closed *bool
	Slots  []ChannelSlot[T]
}

func (c ChannelView[T]) Park(id, branch int, send bool, v T) {
	rank := 1
	for _, s := range c.Slots {
		if s.Rank != 0 {
			rank++
		}
	}
	c.Slots[id] = ChannelSlot[T]{Rank: rank, Case: branch, Send: send, Value: v}
}

func (c ChannelView[T]) Cancel(id int) {
	rank := c.Slots[id].Rank
	if rank == 0 {
		return
	}
	c.Slots[id] = ChannelSlot[T]{}
	for i, s := range c.Slots {
		if s.Rank > rank {
			c.Slots[i].Rank--
		}
	}
}

func (c ChannelView[T]) first(send bool) int {
	best := -1
	for i, s := range c.Slots {
		if s.Rank != 0 && s.Send == send && (best < 0 || s.Rank < c.Slots[best].Rank) {
			best = i
		}
	}
	return best
}

func (c ChannelView[T]) CanSend() bool {
	return *c.Closed || *c.N < len(c.Buffer) || c.first(false) >= 0
}

func (c ChannelView[T]) CanReceive() bool { return *c.Closed || *c.N > 0 || c.first(true) >= 0 }

func (c ChannelView[T]) complete(id int, v T, failed bool, cancel func(int)) {
	slot := c.Slots[id]
	cancel(id)
	c.Slots[id] = ChannelSlot[T]{Case: slot.Case, Done: true, Value: v, Failed: failed}
}

func (c ChannelView[T]) Take(id int) T {
	s := c.Slots[id]
	if !s.Done {
		panic("missing handoff")
	}
	if s.Failed {
		panic("send on closed channel")
	}
	c.Slots[id] = ChannelSlot[T]{}
	return s.Value
}

func (c ChannelView[T]) Send(v T, cancel func(int)) {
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

func (c ChannelView[T]) Receive(cancel func(int)) T {
	var zero, out T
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

func (c ChannelView[T]) Close(cancel func(int)) {
	if *c.Closed {
		panic("close of closed channel")
	}
	*c.Closed = true
	var zero T
	for id, s := range c.Slots {
		if s.Rank > 0 {
			c.complete(id, zero, s.Send, cancel)
		}
	}
}
