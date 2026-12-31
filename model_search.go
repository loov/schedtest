package schedtest

import (
	"reflect"

	"github.com/loov/schedtest/internal/search"
)

func (p *modelExecution) SharedMemory() bool { return p.sharedMemory }
func (p *modelExecution) Reference() bool    { return p.reference }
func (p *modelExecution) Indexed() bool      { return p.indexed != nil }
func (p *modelExecution) Asymmetry() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asymmetric
}

func (p *modelExecution) RecordAsymmetry(why string) {
	p.mu.Lock()
	p.asymmetric = why
	p.mu.Unlock()
}

func (p *modelExecution) Logged(changes any, history func([]Event) []WaitEdge) bool {
	return reflect.ValueOf(changes) == reflect.ValueOf(p.snapshotChanges) && reflect.ValueOf(history) == reflect.ValueOf(p.replayHistory)
}

func (p *modelExecution) Labels() ([]string, map[int]bool) { return p.entryLabels, p.setupChildren }
func (p *modelExecution) Predicate(name string) (func(ModelState) bool, bool) {
	fn, ok := p.predicates[name]
	if !ok {
		return nil, false
	}
	return func(state ModelState) bool { return p.holds(state, fn) }, true
}

func managed[M modelMachine | Compiled](m M) *modelExecution {
	exec := search.ManagedOf(modelMachine(m))
	if exec == nil {
		return nil
	}
	return exec.(*modelExecution)
}
