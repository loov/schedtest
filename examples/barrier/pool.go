// Package barrier runs a pool of workers that each process one job, and
// a reporter that waits for the pool before it records how many jobs
// were processed. The first worker opens the shared output, once.
package barrier

import (
	"sync"
	"sync/atomic"
)

// Pool opens a shared output once and counts completed jobs for the reporter.
type Pool struct {
	// stats lets workers count in parallel while the reporter reads
	// the total alone.
	stats     sync.RWMutex
	done      sync.WaitGroup
	setup     sync.Once
	processed atomic.Int64
	// opened counts how often the output was opened, reported holds the
	// reporter's total.
	opened, reported int
}

// Work processes one job and marks the worker done.
func (p *Pool) Work() {
	p.setup.Do(func() { p.opened++ })
	p.stats.RLock()
	p.processed.Add(1)
	p.stats.RUnlock()
	p.done.Done()
}

// Report waits for every worker, then records the processed count.
func (p *Pool) Report() {
	p.done.Wait()
	p.stats.Lock()
	n := p.processed.Load()
	p.reported = int(n)
	p.stats.Unlock()
}

// NewPool registers the number of workers before Report can wait. Call Work once for each job.
func NewPool(workers int) *Pool {
	p := new(Pool)
	p.done.Add(workers)
	return p
}
