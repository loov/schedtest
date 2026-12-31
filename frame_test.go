package schedtest_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// local keeps the actor's choice across a suspension.
type local struct{ value int }

// EncodeState includes the pending choice in the state key.
func (f *local) EncodeState(s *schedtest.State) { s.Int(f.value) }

// TestLocalSurvivesPruning checks that different saved choices reach the same
// gate without merging.
func TestLocalSurvivesPruning(t *testing.T) {
	var got []int
	schedtest.Search(t, func(r *schedtest.Scheduler) {
		r.Go(func(a *schedtest.Actor) {
			var f local
			a.Track(&f)
			f.value = a.Choose("pick", 2)
			if f.value >= 0 && a.Step("consume") {
				got = append(got, f.value)
			}
		})
		r.State = func(*schedtest.State) {}
	}, schedtest.Options{})
	if fmt.Sprint(got) != "[0 1]" {
		t.Fatal(got)
	}
}

// TestTrackedNativeWait checks that both choices remain visible after a native
// wait.
func TestTrackedNativeWait(t *testing.T) {
	var releasedValues []int
	schedtest.Search(t, func(r *schedtest.Scheduler) {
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
	}, schedtest.Options{})
	if fmt.Sprint(releasedValues) != "[0 1]" {
		t.Fatal(releasedValues)
	}
}

// TestFragment checks that an encoded fragment stays cached until
// invalidation.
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

// TestNativeArguments keeps calls with different arguments distinct while the
// native method waits.
func TestNativeArguments(t *testing.T) {
	var seen [2]bool
	schedtest.Search(t, func(r *schedtest.Scheduler) {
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
	}, schedtest.Options{Exact: true})
	if !seen[0] || !seen[1] {
		t.Fatal(seen)
	}
}

// TestEnterSite checks that a step taken by Enter reports the wrapper's
// line, so wrappers with equal labels keep distinct sites.
func TestEnterSite(t *testing.T) {
	_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
		s.Go("a", func(a *schedtest.Actor) {
			defer a.Enter("call", nil)()
			panic("boom")
		})
	}, schedtest.Options{})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || len(f.Events) != 2 || !strings.Contains(f.Events[1].Site, "frame_test.go") {
		t.Fatal(err)
	}
}

// TestEnterExactIDs checks that actors that start together can encode
// fragments in their arguments with exact IDs. Run it with -race.
func TestEnterExactIDs(t *testing.T) {
	for _, opts := range []schedtest.Options{{Exact: true}, {Audit: true}} {
		opts.MaxRuns = 20
		schedtest.Search(t, func(r *schedtest.Scheduler) {
			var parts [4]schedtest.Fragment
			for i := range parts {
				r.Go(func(a *schedtest.Actor) {
					defer a.Enter("call", func(s *schedtest.State) {
						parts[i].Append(s, func(s *schedtest.State) { s.Int(i) })
					})()
				})
			}
			r.State = func(*schedtest.State) {}
		}, opts)
	}
}

// A native wait retains the location that determines where execution
// resumes. Both branches have the same shared state and no saved locals.
func TestNativeWaitSites(t *testing.T) {
	for _, enter := range []bool{false, true} {
		for _, track := range []bool{false, true} {
			for _, opts := range []schedtest.Options{{Exhaustive: true}, {}, {Exact: true}, {Audit: true}} {
				var seen [2]bool
				schedtest.Search(t, func(r *schedtest.Scheduler) {
					ready, wake := make(chan struct{}), make(chan struct{})
					released := false
					r.Go(func(a *schedtest.Actor) {
						if track {
							a.Track(new(local))
						}
						switch a.Choose("attempt", 2) {
						case 0:
							if enter {
								defer a.Enter("wait", nil)()
							} else if !a.Step("wait") {
								return
							}
							close(ready)
							<-wake
							if released {
								seen[0] = true
							}
						case 1:
							if enter {
								defer a.Enter("wait", nil)()
							} else if !a.Step("wait") {
								return
							}
							close(ready)
							<-wake
							if released {
								seen[1] = true
							}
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
				}, opts)
				if !seen[0] || !seen[1] {
					t.Errorf("enter=%t track=%t exact=%t audit=%t: reached %v", enter, track, opts.Exact, opts.Audit, seen)
				}
			}
		}
	}
}
