// Package mailbox compares native and controlled condition waits.
package mailbox

import (
	"sync"

	"github.com/loov/schedtest"
)

//go:generate go run ../../cmd/schedgen -in actors.go -out frames.go

type Mailbox struct {
	mu             sync.Mutex
	ready          sync.Cond
	Sent, Received bool
}

//schedtest:actor
func Receive(a *schedtest.Actor, w *Mailbox) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for !w.Sent {
		w.ready.Wait()
	}
	w.Received = true
}

//schedtest:actor
func Send(a *schedtest.Actor, w *Mailbox) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.Sent = true
	w.ready.Signal()
}

//schedtest:scenario Delivery Receive Send
//schedtest:scenario Contended Receive*2 Send*2
//schedtest:scenario Stuck Receive
//schedtest:scenario Timed Receive Send@1ms Send@2ms
