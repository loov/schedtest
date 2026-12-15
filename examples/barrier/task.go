// Package barrier checks that both workers finish before inspection.
package barrier

import (
	"sync"
	"sync/atomic"
)

type Task struct {
	gate              sync.RWMutex
	ready             sync.WaitGroup
	once              sync.Once
	count             atomic.Int64
	started, finished int
}

func (w *Task) Work() {
	w.once.Do(func() { w.started++ })
	w.gate.RLock()
	w.count.Add(1)
	w.gate.RUnlock()
	w.ready.Done()
}

func (w *Task) Inspect() {
	w.ready.Wait()
	w.gate.Lock()
	n := w.count.Load()
	w.finished = int(n)
	w.gate.Unlock()
}
