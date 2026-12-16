package mailbox

import (
	"reflect"
	"testing"

	"github.com/loov/schedtest"
)

//go:generate go run ../../cmd/schedgen
//schedtest:scenario Ready Result.Wait Result.Set
//schedtest:scenario Contended Result.Wait*2 Result.Set*2
//schedtest:scenario Stuck Result.Wait
//schedtest:scenario Timed Result.Wait Result.Set@1ms Result.Set@2ms

func TestBothOrders(t *testing.T) {
	plan := newReady()
	var seen bool
	plan.Check = func(s readyState) error {
		seen = s.World.Seen && s.World.Done
		return nil
	}
	stats := schedtest.Test(t, plan, schedtest.WithOptions(schedtest.Options{
		Trace: func(path []schedtest.Choice) {
			if !seen {
				t.Errorf("no result on %v", path)
			}
		},
	}), schedtest.Replay)
	if stats.Runs != 2 {
		t.Fatal(stats)
	}
}

func TestNativeResult(t *testing.T) {
	var result *Result
	stats := schedtest.Search(t, schedtest.Options{Trace: func(path []schedtest.Choice) {
		if !result.Done || !result.Seen {
			t.Errorf("no result on %v", path)
		}
	}}, func(r *schedtest.Run) {
		result = new(Result)
		result.ready.L = &result.mu
		r.Go(func(a *schedtest.Actor) {
			if a.Step("wait") {
				result.Wait()
			}
		})
		r.Go(func(a *schedtest.Actor) {
			if a.Step("set") {
				result.Set()
			}
		})
	})
	if !stats.Complete || stats.Runs != 2 {
		t.Fatal(stats)
	}
}

func TestCopies(t *testing.T) {
	compare(t, newReady())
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
