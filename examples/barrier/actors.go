// Package barrier checks that both workers finish before inspection.
package barrier

import (
	"sync"
	"sync/atomic"
)

//go:generate go run ../../cmd/schedgen -in actors.go -out frames.go

type Task struct {
	gate              sync.RWMutex
	ready             sync.WaitGroup
	once              sync.Once
	count             atomic.Int64
	started, finished int
}

//schedtest:actor
func (w *Task) Work() {
	w.once.Do(func() { w.started++ })
	w.gate.RLock()
	w.count.Add(1)
	w.gate.RUnlock()
	w.ready.Done()
}

//schedtest:actor
func (w *Task) Inspect() {
	w.ready.Wait()
	w.gate.Lock()
	n := w.count.Load()
	w.finished = int(n)
	w.gate.Unlock()
}

//schedtest:scenario Pool Work*2 Inspect
