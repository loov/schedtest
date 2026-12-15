// Package mailbox delivers a notification to a waiting receiver.
package mailbox

import "sync"

type Mailbox struct {
	mu             sync.Mutex
	ready          sync.Cond
	Sent, Received bool
}

func (w *Mailbox) Receive() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for !w.Sent {
		w.ready.Wait()
	}
	w.Received = true
}

func (w *Mailbox) Send() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.Sent = true
	w.ready.Signal()
}
