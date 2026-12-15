package mailbox

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestBothOrders(t *testing.T) {
	var box *MailboxControlled
	stats := schedtest.Search(t, schedtest.Options{Trace: func(path []schedtest.Choice) {
		if !box.Received || !box.Sent {
			t.Errorf("no delivery on %v", path)
		}
	}}, func(r *schedtest.Run) {
		box = NewMailboxControlled(r)
		r.Go(func(a *schedtest.Actor) { new(ReceiveFrame).Run(a, box) })
		r.Go(func(a *schedtest.Actor) { new(SendFrame).Run(a, box) })
		r.State = box.EncodeState
	})
	if stats.Runs != 2 {
		t.Fatal(stats)
	}
}

func TestNativeMailbox(t *testing.T) {
	var box *Mailbox
	stats := schedtest.Search(t, schedtest.Options{Trace: func(path []schedtest.Choice) {
		if !box.Sent || !box.Received {
			t.Errorf("no delivery on %v", path)
		}
	}}, func(r *schedtest.Run) {
		box = new(Mailbox)
		box.ready.L = &box.mu
		r.Go(func(a *schedtest.Actor) {
			if a.Step("receive") {
				Receive(a, box)
			}
		})
		r.Go(func(a *schedtest.Actor) {
			if a.Step("send") {
				Send(a, box)
			}
		})
	})
	if !stats.Complete || stats.Runs != 2 {
		t.Fatal(stats)
	}
}
