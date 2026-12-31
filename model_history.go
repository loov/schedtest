package schedtest

import (
	"fmt"
	"maps"
	"slices"

	"github.com/loov/schedtest/internal/modelruntime"
	"golang.org/x/tools/go/ssa"
)

// history tracks synchronization during diagnostic replay. The heap stays in
// allocation order so resource addresses remain stable.
type history struct {
	eventHistory
	writes         map[int64]int
	old            map[int64]int64 // values before the current step wrote them
	reads          map[int]map[int64]int
	locks          map[int64]int
	readerReleases map[int64][]int
	releases       map[int64]int // Cond reacquires a mutex without loading it
	waits          map[int]int
	signals        map[int64]int
	contract       int // causes of the event before the running contract
	olds           []oldRead
}

// Both replay engines record the preceding step of an actor and the
// step that delivered its pending operation before any observed writes.
type eventHistory struct {
	event *Event
	last  map[int]int
	woken map[int][]int
}

func newEventHistory() eventHistory {
	return eventHistory{last: map[int]int{}, woken: map[int][]int{}}
}

func (h *eventHistory) begin(event *Event) {
	h.event = event
	// Replaying a path replaces the previous synchronization records.
	event.Sync = nil
	// A nil slice means this step has no dependency information.
	event.Causes = []int{}
	if id := event.Choice.Actor; id >= 0 {
		h.after(h.last[id])
		h.last[id] = event.Step
		for _, wake := range h.woken[id] {
			h.after(wake)
		}
		delete(h.woken, id)
	}
}

// oldRead holds the steps that explain an old value, which the function fn
// saved at pc. The check that uses the value runs in the same frame or, for
// ensures, in a deferred call above it. A new frame at depth drops it.
type oldRead struct {
	actor, depth, pc int
	fn               *ssa.Function
	causes           []int
}

// saveOld keeps the causes that the running contract found, which ends
// without a verdict because it only saved an old value.
func (h *history) saveOld(t *thread) {
	id, depth, f := h.event.Choice.Actor, len(t.frames), t.top()
	h.olds = slices.DeleteFunc(h.olds, func(o oldRead) bool {
		return o.actor == id && (o.depth > depth || o.depth == depth && (o.fn != f.fn || o.pc == f.pc))
	})
	if causes := h.event.Causes[h.contract:]; len(causes) > 0 {
		h.olds = append(h.olds, oldRead{id, depth, f.pc, f.fn, slices.Clone(causes)})
	}
}

// explainOld adds the causes of the old values that a failed check of t can
// have used.
func (h *history) explainOld(t *thread) {
	n := len(t.frames)
	// An ensures runs in a deferred call of the function that saved.
	deferred := n > 1 && (t.frames[n-2].unwind != 0 || isRunDefers(t.frames[n-2]))
	for _, o := range h.olds {
		if o.actor == h.event.Choice.Actor && (o.depth == n || deferred && o.depth == n-1) && t.frames[o.depth-1].fn == o.fn {
			for _, step := range o.causes {
				h.after(step)
			}
		}
	}
}

// isRunDefers reports whether f runs its deferred calls before a return.
func isRunDefers(f frame) bool {
	_, ok := f.code[f.pc].(*ssa.RunDefers)
	return ok
}

// start links a child to its launch and discards the previous occupant's
// private history. Writes and releases belong to the resource and survive.
func (h *history) start(id int) {
	if h == nil {
		return
	}
	// A child can exit holding a mutex. The new occupant did not
	// acquire it, and the wait graph has no node for the old one.
	if h.last[id] != 0 {
		maps.DeleteFunc(h.locks, func(_ int64, owner int) bool { return owner == id })
	}
	h.last[id] = h.event.Step
	delete(h.reads, id)
	delete(h.waits, id)
	delete(h.woken, id)
	h.olds = slices.DeleteFunc(h.olds, func(o oldRead) bool { return o.actor == id })
}

// enter drops the old values of returned calls when the actor of the step
// pushes t's top frame. Other threads start in its step, but the children
// that a step starts have no old values yet.
func (h *history) enter(s *image, t *thread) {
	id, depth := h.event.Choice.Actor, len(t.frames)
	if len(h.olds) == 0 || id < 0 || t != &s.actors[id] {
		return
	}
	h.olds = slices.DeleteFunc(h.olds, func(o oldRead) bool { return o.actor == id && o.depth >= depth })
}

// resource names the object and field at addr for a synchronization trace.
func (s *image) resource(addr int64) string {
	if obj := s.objectAt(addr); obj != nil {
		name, _ := s.word(*obj, addr-obj.base)
		return fmt.Sprintf("%s@%d", name, addr)
	}
	return fmt.Sprintf("heap[%d]", addr)
}

// note records a synchronization action and its dependencies during replay.
func (s *image) note(action string, addr int64) {
	h := s.log
	if h == nil {
		return
	}
	e := h.event
	id := e.Choice.Actor
	switch action {
	case "read", "write":
		h.memory(action, addr, s.resource(addr))
		return
	case "rlock":
		h.after(h.releases[addr])
	case "runlock":
		if h.readerReleases == nil {
			h.readerReleases = map[int64][]int{}
		}
		h.readerReleases[addr] = append(h.readerReleases[addr], e.Step)
	case "lock":
		h.after(h.releases[addr])
		for _, step := range h.readerReleases[addr] {
			h.after(step)
		}
		delete(h.readerReleases, addr)
		h.locks[addr] = id
	case "unlock":
		h.releases[addr] = e.Step
		delete(h.locks, addr)
	case "wait":
		h.waits[id] = e.Step
	case "signal", "broadcast":
		h.signals[addr] = e.Step
	}
	e.Sync = append(e.Sync, action+" "+s.resource(addr))
}

// memory describes an access before the replay engine updates its
// last-writer table. Both the model and the compiled machine identify
// overwrites by the accessed address even if the value did not change.
func (h *history) memory(action string, addr int64, resource string) {
	e := h.event
	id := e.Choice.Actor
	last := h.writes[addr]
	desc := action + " " + resource
	if action == "read" {
		if h.reads[id] == nil {
			h.reads[id] = make(map[int64]int)
		}
		h.reads[id][addr] = e.Step
		if last > 0 {
			desc += fmt.Sprintf(" from step %d", last)
		}
	} else {
		if read := h.reads[id][addr]; read > 0 && last > read {
			desc += fmt.Sprintf(" (read at step %d, overwritten at step %d)", read, last)
			h.after(read)
			h.after(last)
		}
		delete(h.reads[id], addr)
	}
	e.Sync = append(e.Sync, desc)
}

// after adds an earlier step to this event's causes once.
func (h *eventHistory) after(step int) {
	if step > 0 && step < h.event.Step && !slices.Contains(h.event.Causes, step) {
		h.event.Causes = append(h.event.Causes, step)
	}
}

// wake consumes a condition ticket. A channel handoff during the
// Locker's Unlock can resume an actor without consuming its ticket.
func (h *history) wake(id int) {
	h.resume(id, h.waits[id])
	delete(h.waits, id)
}

// resume links the step that parked the actor to the one that woke it.
func (h *eventHistory) resume(id, parked int) {
	h.after(parked)
	h.woken[id] = append(h.woken[id], h.event.Step)
	h.event.Sync = append(h.event.Sync, fmt.Sprintf("wake actor %d", id))
}

// history replays the schedule to annotate events and recover outstanding
// waits. It takes the steps with resume as well, which collects garbage, to
// learn how much memory the search had left before each step.
func (p *modelExecution) history(events []Event, resume func(ModelState, Choice) ModelState) []WaitEdge {
	live := make([]int64, len(events))
	var state ModelState
	for i := range events {
		p.mu.Lock()
		live[i] = p.view(state).size
		p.mu.Unlock()
		if i+1 < len(events) {
			state = resume(state, events[i].Choice)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.view(0).copyAll()
	// The replay advances without sealing. It must start from a committed
	// image so the first write acquires private buffers from the store.
	s.mustBeSealed()
	s.log = &history{
		eventHistory: newEventHistory(),
		reads:        map[int]map[int64]int{}, writes: map[int64]int{}, locks: map[int64]int{}, releases: map[int64]int{},
		waits: map[int]int{}, signals: map[int64]int{},
	}
	for i := range events {
		s.log.begin(&events[i])
		c := events[i].Choice
		if c.Actor >= 0 {
			// The events come from replaying the same machine, so a
			// choice it no longer offers is a model bug.
			if _, n := s.offer(c.Actor); c.Variant < 0 || c.Variant >= n {
				panic(modelruntime.Limitation(fmt.Sprintf("internal error: history replay diverged at step %d", events[i].Step)))
			}
		}
		s.uncounted = s.size - live[i]
		s.log.old = map[int64]int64{}
		before := s.now
		s.advance(c)
		s.recordedChanges(&events[i], before)
		if s.failure != "" {
			break
		}
	}
	// Inspecting the remaining waits reads channels on behalf of other
	// actors. The last event is complete and must not inherit those reads.
	h := s.log
	s.log = nil
	var edges []WaitEdge
	for id, t := range s.actors {
		edge := WaitEdge{Actor: id, AcquiredBy: -1}
		switch {
		case t.variants == communication:
			if _, n := s.offer(id); n != 0 {
				continue
			}
			var buf [4]endpoint
			cases, hasDefault := s.parked(&t).endpoints(buf[:0])
			if len(cases) == 0 && !hasDefault {
				edge.Operation = "select"
				edge.Resource = "no cases"
				edge.Reason = "an empty select blocks forever"
				edges = append(edges, edge)
			}
			for _, op := range cases {
				edge.Operation = "receive"
				if op.send {
					edge.Operation = "send"
				}
				edge.Resource = "nil channel"
				edge.Reason = "a nil channel never becomes ready"
				if op.addr != 0 {
					edge.Resource = fmt.Sprintf("channel at %d", op.addr)
					edge.Reason = channelWaitReason(op.send, s.load(op.addr), s.load(op.addr+2))
				}
				edges = append(edges, edge)
			}
			continue
		case t.variants < 0 && t.mutex != 0 && !s.ready(&t):
			edge.Resource = s.resource(t.mutex)
			edge.Operation = t.gate
			n := s.load(t.mutex)
			switch t.variants {
			case directiveLock, directiveRLock:
				edge.Reason = "a contract waits until the lock is free"
				edge.AcquiredBy = s.holder(t.mutex)
			case groupWait:
				edge.Reason = fmt.Sprintf("counter is %d", n)
			case onceDo:
				edge.Reason = "initializer has not returned"
			case readLock, writerArrived:
				if n < 0 {
					edge.Reason = "writer holds the lock"
				} else {
					edge.Reason = "writer is queued"
				}
			case writeLock:
				if n < 0 {
					edge.Reason = "writer holds the lock"
				} else {
					edge.Reason = fmt.Sprintf("%d active read locks", n)
				}
			}
		case t.waiting():
			edge.Resource = s.resource(t.cond)
			edge.Operation = "Cond.Wait"
			edge.Since = h.waits[id]
			edge.LastNotify = h.signals[t.cond]
		case t.variants > 0 && t.mutex != 0 && s.load(t.mutex) != 0:
			edge.Resource = s.resource(t.mutex)
			edge.Operation = "Mutex.Lock"
			if owner, ok := h.locks[t.mutex]; ok {
				edge.AcquiredBy = owner
			}
		default:
			continue
		}
		edges = append(edges, edge)
	}
	return edges
}

func channelWaitReason(send bool, capacity, n int64) string {
	if capacity > 0 {
		return fmt.Sprintf("buffer holds %d of %d values", n, capacity)
	}
	if send {
		return "no waiting receiver"
	}
	return "no waiting sender"
}
