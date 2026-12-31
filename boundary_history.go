//go:build schedtest_ssa

package schedtest

import (
	"fmt"

	"github.com/loov/schedtest/internal/search"
)

// BindWaitGroupHistory reports waits on counters still above zero.
func BindWaitGroupHistory[S comparable](m *search.Machine[S], wait func(*S, int) (string, int32)) {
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

// ChannelStep describes a direct send or receive before a transition.
// A completed handoff resumes the actor without accessing the channel.
type ChannelStep struct {
	Active, Send   bool
	Peer, Len, Cap int
}

// BindChannelHistory tracks writers during failure replay. The writer
// list belongs to that replay so concurrent searches stay independent.
func BindChannelHistory[S comparable](m *search.Machine[S], step func(*S, Choice) ChannelStep) {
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
