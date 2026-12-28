package schedtest

import "fmt"

// The channel history requires a single channel and no other fields,
// so it cannot also be present on a machine with a WaitGroup.
func (m *Machine[S]) bindSSAWaitGroupHistory(wait func(*S, int) (string, int32)) {
	initial, actors, resume := m.Initial, m.Actors, m.Resume
	m.History = func(events []Event) []WaitEdge {
		s := initial
		for _, event := range events {
			s = resume(s, event.Choice)
		}
		var edges []WaitEdge
		for id := range actors {
			if resource, count := wait(&s, id); count > 0 {
				edges = append(edges, WaitEdge{
					Actor: id, AcquiredBy: -1, Operation: "WaitGroup.Wait", Resource: resource,
					Reason: fmt.Sprintf("counter is %d", count),
				})
			}
		}
		return edges
	}
}

// ssaChannelStep describes a direct send or receive before a transition.
// A completed handoff resumes the actor without accessing the channel.
type ssaChannelStep struct {
	Active, Send   bool
	Peer, Len, Cap int
}

// Replay only failed paths. Writers belong to this replay, never to the
// comparable snapshot or to a machine shared by concurrent searches.
func (m *Machine[S]) bindSSAChannelHistory(step func(*S, Choice) ssaChannelStep) {
	initial, actors, offer, resume := m.Initial, m.Actors, m.Offer, m.Resume
	m.History = func(events []Event) []WaitEdge {
		s := initial
		h := newEventHistory()
		var lengthWriter int
		var writers []int
		for i := range events {
			c := events[i].Choice
			h.begin(&events[i])
			if c.Actor < 0 {
				// Clock jumps have no frame to inspect.
				s = resume(s, c)
				continue
			}
			if op := step(&s, c); op.Active {
				h.after(lengthWriter)
				if op.Peer >= 0 {
					h.resume(op.Peer, h.last[op.Peer])
				} else {
					lengthWriter = events[i].Step
				}
				if writers == nil {
					writers = make([]int, op.Cap)
				}
				if op.Send {
					if op.Peer < 0 {
						writers[op.Len] = events[i].Step
					}
				} else {
					// The model reads and rewrites every occupied slot on
					// dequeue. A handoff on a full channel does the same,
					// replacing the tail without changing the length.
					for j := range op.Len {
						h.after(writers[j])
						writers[j] = events[i].Step
					}
				}
			}
			s = resume(s, c)
		}
		// Looking for blocked actors must never add causes to an event.
		var edges []WaitEdge
		for id := range actors {
			if _, n := offer(s, id); n != 0 {
				continue
			}
			op := step(&s, Choice{Actor: id, Variant: -1})
			if !op.Active {
				continue
			}
			edge := WaitEdge{Actor: id, AcquiredBy: -1, Operation: "receive", Resource: "channel"}
			if op.Send {
				edge.Operation = "send"
			}
			edge.Reason = channelWaitReason(op.Send, int64(op.Cap), int64(op.Len))
			edges = append(edges, edge)
		}
		return edges
	}
}

// Each memory gate performs exactly one scalar access on resume.
// Replay into private tables so restoring a snapshot or retrying a
// shorter schedule never reuses a previous writer. Keep the existing
// wait graph for a path that ends blocked on a WaitGroup.
func (m *Machine[S]) bindSSAMemoryHistory(access func(*S, int) (int64, string), syncs ...func(*S, *S, int, func(int, string))) {
	initial, resume, waits := m.Initial, m.Resume, m.History
	m.History = func(events []Event) []WaitEdge {
		h := history{
			eventHistory: newEventHistory(),
			reads:        map[int]map[int64]int{}, writes: map[int64]int{},
		}
		// Locks and counters have their own field numbers. An unlock
		// or Done may run after a scalar access in the same step.
		last := map[int]int{}
		note := func(field int, action string) {
			h.after(last[field])
			if action != "wait" {
				last[field] = h.event.Step
			}
			if action == "lock" || action == "unlock" || action == "rlock" || action == "runlock" {
				h.event.Sync = append(h.event.Sync, fmt.Sprintf("%s W%d", action, field))
			}
		}
		s := initial
		for i := range events {
			c := events[i].Choice
			h.begin(&events[i])
			if c.Actor < 0 {
				// Clock jumps have no frame to inspect.
				s = resume(s, c)
				continue
			}
			if addr, kind := access(&s, c.Actor); kind != "" {
				h.memory(kind, addr, fmt.Sprintf("word[%d]", addr))
				if kind == "read" {
					h.after(h.writes[addr])
				} else {
					h.writes[addr] = events[i].Step
				}
			}
			next := resume(s, c)
			for _, record := range syncs {
				record(&s, &next, c.Actor, note)
			}
			s = next
		}
		if waits != nil {
			return waits(events)
		}
		return nil
	}
}
