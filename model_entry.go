package schedtest

import "reflect"

// bindEntry keeps the proof about interpreted steps local to the model that
// provided them. A replacement Check can observe actor positions directly.
// The other observers need no comparison: Explore refuses a reduction with
// CheckTransition, Eventually or Responses, Canonical only applies with
// symmetry, which entry refuses, and the reduction keeps every terminal
// state, so Terminal sees the same states. Verify relies on the last.
func (p *program) bindEntry(m *Machine[ModelState]) {
	original := *m
	m.entry = func(current Machine[ModelState]) ([]Choice, func(ModelState) bool) {
		if current.Initial != original.Initial || current.Actors != original.Actors ||
			reflect.ValueOf(current.Offer) != reflect.ValueOf(original.Offer) ||
			reflect.ValueOf(current.Resume) != reflect.ValueOf(original.Resume) ||
			reflect.ValueOf(current.Check) != reflect.ValueOf(original.Check) ||
			reflect.ValueOf(current.Delay) != reflect.ValueOf(original.Delay) {
			return nil, nil
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.entryPlan(p.view(original.Initial))
	}
}

// entryPlan moves a read-only first step to the front of the schedule.
// Until the actor takes its second step, a pending mutex acquisition or
// explicit choice is invisible to the other actors. A step that changes
// any of its inputs invalidates this argument even on a visited edge.
func (p *program) entryPlan(root *image) ([]Choice, func(ModelState) bool) {
	if p.guarded || p.fixedEnd > flatLimit || len(p.checks)+len(p.typeChecks) != 0 || len(root.timers) != 0 {
		return nil, nil
	}
	var prefix []Choice
	var inputs []cell
	for id := range p.entryLabels {
		t := &root.actors[id]
		c := Choice{Actor: id, Label: t.gate}
		n := root.fork(id)
		var a Access
		n.tracking = &a
		w := new(workspace)
		w.record = &w.cache
		n.advanceWith(c, w)
		n.discardWrites()
		if a.Write != 0 || a.Read&clockBit != 0 || a.Unknown || a.Probe ||
			w.record == nil || n.failure != "" || len(n.objects) != p.fixed || len(n.timers) != 0 {
			continue
		}
		next := &n.actors[id]
		if next.variants <= 0 || next.cond != 0 || next.signal != 0 {
			continue
		}
		if next.mutex == 0 {
			f := next.top()
			switch f.ops[f.pc].call {
			case "schedtest.Actor.Step", "schedtest.Actor.Choose", "schedtest.Actor.ChooseNamed":
			default:
				continue
			}
		}
		prefix = append(prefix, c)
		for _, addr := range w.record.touched {
			inputs = append(inputs, cell{addr, root.load(addr)})
		}
	}
	if len(inputs) == 0 {
		return prefix, nil
	}
	return prefix, func(id ModelState) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		s := p.view(id)
		for _, input := range inputs {
			if s.load(input.addr) != input.value {
				return false
			}
		}
		return true
	}
}
