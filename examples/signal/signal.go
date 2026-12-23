// Package signal hands a result to one waiter with sync.Cond.Signal. Set
// may signal before anyone waits, which wakes nobody.
package signal

import "sync"

// Result holds a value that becomes ready once. Create one with NewResult.
type Result struct {
	mu    sync.Mutex
	ready sync.Cond
	Done  bool
}

// Wait blocks until Set has run.
func (r *Result) Wait() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for !r.Done {
		r.ready.Wait()
	}
}

// Set marks the result ready and wakes one waiter, if any.
func (r *Result) Set() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Done = true
	r.ready.Signal()
}

// NewResult returns a result ready for Wait or Set.
func NewResult() *Result {
	r := new(Result)
	r.ready.L = &r.mu
	return r
}
