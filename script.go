package schedtest

import (
	"github.com/loov/schedtest/internal/search"
	"golang.org/x/tools/go/ssa"
)

func (p *modelExecution) holds(state ModelState, fn int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.view(state).evaluate(fn) != 0
}

// Read the names from the suspended call. They are already part of the
// snapshot, so ordinary exploration needs no extra state for scripts.
func (p *modelExecution) NamedVariant(state ModelState, id int, name string) (int, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.view(state)
	suspended := &s.actors[id]
	if !suspended.started || suspended.variants == delivered {
		return 0, false, nil
	}
	f := suspended.top()
	if !f.ops[f.pc].op.is("schedtest.Actor.ChooseNamed") {
		return 0, false, nil
	}
	t := suspended.clone()
	f = t.top()
	v := executor{image: s, t: &t}
	base, n, _, _ := v.slice(f.code[f.pc].(*ssa.Call).Call.Args[2])
	index, err := search.ChoiceIndex(name, n, func(i int64) string { return p.text[v.Load(base+i)] })
	return index, true, err
}
