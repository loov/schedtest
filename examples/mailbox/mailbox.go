// Package mailbox hands a job's result to whoever waits for it. Wait
// blocks until Set runs. A retried job can call Set again, which
// changes nothing.
package mailbox

import "sync"

// Result lets any number of waiters observe one job's completion.
// Create one with NewResult.
type Result struct {
	mu    sync.Mutex
	ready sync.Cond
	// Done reports that Set ran. Seen reports that a Wait returned.
	Done, Seen bool
}

// Wait blocks until the result is set.
func (r *Result) Wait() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for !r.Done {
		r.ready.Wait()
	}
	r.Seen = true
}

// Set marks the result done and wakes every waiter.
func (r *Result) Set() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Done = true
	r.ready.Broadcast()
}

// NewResult returns a result ready for Wait or Set.
func NewResult() *Result {
	r := new(Result)
	r.ready.L = &r.mu
	return r
}
