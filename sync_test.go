package schedtest_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// TestWakeOrders checks both arrival and wake orders under Signal and
// Broadcast.
func TestWakeOrders(t *testing.T) {
	for _, signal := range []bool{false, true} {
		var arrival, wake string
		orders := make(map[string]bool)
		stats := schedtest.Search(t, func(r *schedtest.Run) {
			arrival, wake = "", ""
			mu := r.NewMutex("queue")
			ready := mu.NewCond("ready")
			both := make(chan struct{})
			for i := range 2 {
				r.Go(func(a *schedtest.Actor) {
					mu.Lock(a)
					defer mu.Unlock()
					arrival += fmt.Sprint(i)
					if len(arrival) == 2 {
						close(both)
					}
					ready.Wait(a)
					wake += fmt.Sprint(i)
					if signal {
						ready.Signal(a)
					}
				})
			}
			r.Go(func(a *schedtest.Actor) {
				<-both
				mu.Lock(a)
				defer mu.Unlock()
				if signal {
					ready.Signal(a)
				} else {
					ready.Broadcast()
				}
			})
			r.State = func(s *schedtest.State) { s.Add("arrival", arrival); s.Add("wake", wake) }
		}, schedtest.Options{Trace: func(_ []schedtest.Choice) {
			orders[arrival+"/"+wake] = true
		}})
		if stats.Runs != 4 || len(orders) != 4 {
			t.Fatal(signal, stats, orders)
		}
	}
}

// TestGather checks that the reader waits for both columns before reusing a
// row slot, even when a writer arrives early for the next row.
func TestGather(t *testing.T) {
	var completed int
	stats := schedtest.Search(t, func(r *schedtest.Run) {
		mu := r.NewMutex("row")
		freed, ready := mu.NewCond("freed"), mu.NewCond("ready")
		var g struct {
			Row, Count int
			Next, Data [2]int
		}
		for i := range 2 {
			r.Go(func(a *schedtest.Actor) {
				for g.Next[i] < 2 {
					mu.Lock(a)
					for g.Next[i] > g.Row {
						freed.Wait(a)
					}
					g.Data[i] = g.Next[i]
					g.Next[i]++
					g.Count++
					if g.Count == 2 {
						ready.Broadcast()
					}
					mu.Unlock()
				}
			})
		}
		r.Go(func(a *schedtest.Actor) {
			for g.Row < 2 {
				mu.Lock(a)
				for g.Count < 2 {
					ready.Wait(a)
				}
				if g.Data != [2]int{g.Row, g.Row} {
					panic("column overwritten")
				}
				g.Count = 0
				g.Row++
				freed.Broadcast()
				mu.Unlock()
			}
			completed++
		})
		r.State = func(s *schedtest.State) { s.Add("g", &g) }
	}, schedtest.Options{})
	if !stats.Complete || completed == 0 || stats.Runs < 2 {
		t.Fatal(stats, completed)
	}
}

// TestSignalSite checks that a failure report places a signal choice at
// the caller's line rather than inside the library.
func TestSignalSite(t *testing.T) {
	_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
		mu := s.NewMutex("queue")
		ready := mu.NewCond("ready")
		waiting := 0
		s.Group("waiter", 2, func(a *schedtest.Actor) {
			mu.Lock(a)
			defer mu.Unlock()
			waiting++
			ready.Wait(a)
		})
		s.Go("signal", func(a *schedtest.Actor) {
			mu.Lock(a)
			defer mu.Unlock()
			if waiting == 2 {
				ready.Signal(a)
				a.Fatal("signalled")
			}
		})
	}, schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "signalled") {
		t.Fatal(err)
	}
	if msg := err.Error(); strings.Contains(msg, " sync.go:") || !strings.Contains(msg, "sync_test.go") {
		t.Fatal(msg)
	}
}
