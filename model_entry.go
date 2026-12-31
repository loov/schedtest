package schedtest

import "github.com/loov/schedtest/internal/search"

// bindEntry keeps the proof about entry steps local to the model that
// provided them, see machineHooks.
func (p *modelExecution) bindEntry(m *search.Machine[ModelState]) {
	original := *m
	search.Bind(m).Entry = func(current search.Machine[ModelState]) ([]Choice, func(ModelState) bool) {
		if !search.Unchanged(&current, &original, search.InEntry) {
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
func (p *modelExecution) entryPlan(root *image) ([]Choice, func(ModelState) bool) {
	if p.guarded || p.fixedEnd > flatLimit || len(p.checks)+len(p.typeChecks) != 0 || len(root.timers) != 0 {
		return nil, nil
	}
	var prefix []Choice
	var inputs []cell
	for id, label := range p.entryLabels {
		c := Choice{Actor: id, Label: label}
		n := root.fork(id)
		var a search.Access
		n.tracking = &a
		w := new(workspace)
		w.record = &w.cache
		n.advanceWith(c, w)
		n.discardWrites()
		if a.Write != 0 || a.Read&clockBit != 0 || a.Unknown || a.Probe ||
			w.record == nil || n.failure != "" || len(n.objects) != 0 || len(n.timers) != 0 {
			continue
		}
		next := &n.actors[id]
		if next.variants <= 0 || next.cond != 0 || next.signal != 0 {
			continue
		}
		if next.mutex == 0 {
			if f := next.top(); !f.ops[f.pc].op.chooses() {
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
