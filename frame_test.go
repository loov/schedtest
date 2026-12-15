package schedtest_test

import (
	"fmt"
	"testing"

	"github.com/loov/schedtest"
)

type local struct{ value int }

func (f *local) EncodeState(s *schedtest.State) { s.Int(f.value) }

func TestLocalSurvivesPruning(t *testing.T) {
	var got []int
	schedtest.Search(t, schedtest.Options{}, func(r *schedtest.Run) {
		r.Go(func(a *schedtest.Actor) {
			var f local
			a.Track(&f)
			f.value = a.Choose("pick", 2)
			if f.value >= 0 && a.Step("consume") {
				got = append(got, f.value)
			}
		})
		r.State = func(*schedtest.State) {}
	})
	if fmt.Sprint(got) != "[0 1]" {
		t.Fatal(got)
	}
}

func TestTrackedNativeWait(t *testing.T) {
	var releasedValues []int
	schedtest.Search(t, schedtest.Options{}, func(r *schedtest.Run) {
		ready, done := make(chan struct{}), make(chan struct{})
		released := false
		r.Go(func(a *schedtest.Actor) {
			var f local
			a.Track(&f)
			f.value = a.Choose("pick", 2)
			if f.value < 0 || !a.Step("wait") {
				return
			}
			close(ready)
			<-done
			if released {
				releasedValues = append(releasedValues, f.value)
			}
		})
		r.Go(func(a *schedtest.Actor) {
			<-ready
			if a.Step("release") {
				released = true
				close(done)
			}
		})
		r.State = func(s *schedtest.State) { s.Bool(released) }
		r.Stop = func() {
			if !released {
				close(done)
			}
		}
	})
	if fmt.Sprint(releasedValues) != "[0 1]" {
		t.Fatal(releasedValues)
	}
}

func TestFragment(t *testing.T) {
	var f schedtest.Fragment
	var h schedtest.State
	calls := 0
	encode := func(s *schedtest.State) { calls++; s.Int(calls) }
	f.Append(&h, encode)
	f.Append(&h, encode)
	f.Invalidate()
	f.Append(&h, encode)
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestNativeArguments(t *testing.T) {
	var seen [2]bool
	schedtest.Search(t, schedtest.Options{Exact: true}, func(r *schedtest.Run) {
		ready, wake := make(chan struct{}), make(chan struct{})
		released := false
		r.Go(func(a *schedtest.Actor) {
			id := a.Choose("attempt", 2)
			if id < 0 {
				return
			}
			defer a.Enter("Next", func(s *schedtest.State) { s.Int(id) })()
			close(ready)
			<-wake
			if released {
				seen[id] = true
			}
		})
		r.Go(func(a *schedtest.Actor) {
			<-ready
			if a.Step("release") {
				released = true
				close(wake)
			}
		})
		r.State = func(s *schedtest.State) { s.Bool(released) }
		r.Stop = func() {
			if !released {
				close(wake)
			}
		}
	})
	if !seen[0] || !seen[1] {
		t.Fatal(seen)
	}
}
