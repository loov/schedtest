package mailbox

import (
	"reflect"
	"testing"

	"github.com/loov/schedtest"
)

//go:generate go run ../../cmd/schedgen
//schedtest:scenario Delivery Mailbox.Receive Mailbox.Send
//schedtest:scenario Contended Mailbox.Receive*2 Mailbox.Send*2
//schedtest:scenario Stuck Mailbox.Receive
//schedtest:scenario Timed Mailbox.Receive Mailbox.Send@1ms Mailbox.Send@2ms

func TestBothOrders(t *testing.T) {
	plan := newDelivery()
	var delivered bool
	plan.Check = func(s deliveryState) error {
		delivered = s.World.Received && s.World.Sent
		return nil
	}
	stats := schedtest.Test(t, plan, schedtest.WithOptions(schedtest.Options{
		Trace: func(path []schedtest.Choice) {
			if !delivered {
				t.Errorf("no delivery on %v", path)
			}
		},
	}), schedtest.Replay)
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
				box.Receive()
			}
		})
		r.Go(func(a *schedtest.Actor) {
			if a.Step("send") {
				box.Send()
			}
		})
	})
	if !stats.Complete || stats.Runs != 2 {
		t.Fatal(stats)
	}
}

func TestCopies(t *testing.T) {
	compare(t, newDelivery())
	compare(t, newContended())
	compare(t, newTimed())
	p := newStuck()
	s := p.Resume(p.Initial, schedtest.Choice{})
	if _, n := p.Offer(s, 0); n != 0 || p.Terminal(s) == nil {
		t.Fatal(s)
	}
}

func compare[S comparable](t *testing.T, p schedtest.Plan[S]) {
	t.Helper()
	var paths [2][][]schedtest.Choice
	var states []S
	for i := range paths {
		p.Check = func(s S) error {
			if i == 1 {
				states = append(states, s)
			}
			return nil
		}
		schedtest.Test(t, p, schedtest.WithOptions(schedtest.Options{Replay: i == 1, Trace: func(path []schedtest.Choice) {
			paths[i] = append(paths[i], path)
			if i == 1 {
				if len(states) != len(path) {
					t.Fatal(states, path)
				}
				s := p.Initial
				for j, c := range path {
					s = p.Resume(s, c)
					if s != states[j] {
						t.Fatalf("after %v: got %+v, want %+v", path[:j+1], states[j], s)
					}
				}
				states = states[:0]
			}
		}}))
	}

	if !reflect.DeepEqual(paths[0], paths[1]) {
		t.Fatal(paths)
	}
}

func TestWaiterSymmetry(t *testing.T) {
	m := newContended()
	full := schedtest.Test(t, m)
	reduced := schedtest.Test(t, m, schedtest.Symmetry, schedtest.VerifyReductions())
	if reduced.States >= full.States {
		t.Fatal(full, reduced)
	}
	t.Log(full, reduced)
}

func TestReversibleWaits(t *testing.T) {
	m := newContended()
	want := schedtest.Test(t, m, schedtest.Symmetry)
	if got := schedtest.Test(t, m, schedtest.Compact, schedtest.Symmetry, schedtest.Audit); got != want {
		t.Fatal(got, want)
	}
	timed := newTimed()
	if got, want := schedtest.Test(t, timed, schedtest.Compact, schedtest.Audit), schedtest.Test(t, timed); got != want {
		t.Fatal(got, want)
	}
}
