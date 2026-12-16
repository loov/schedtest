package schedtest_test

import (
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// TestPendingCallback covers a timer that has fired but still needs the lock
// when the operation it would cancel finishes.
func TestPendingCallback(t *testing.T) {
	var outcomes [3]bool
	schedtest.Search(t, func(r *schedtest.Run) {
		mu := r.NewMutex("job")
		retired := false
		timer := r.AfterFunc("timeout", time.Hour, func(a *schedtest.Actor) {
			mu.Lock(a)
			defer mu.Unlock()
			if retired {
				outcomes[2] = true
			} else {
				outcomes[1] = true
			}
		})
		r.Go(func(a *schedtest.Actor) {
			mu.Lock(a)
			defer mu.Unlock()
			if timer.Stop() {
				outcomes[0] = true
			}
			retired = true
		})
		r.State = func(s *schedtest.State) { s.Bool(retired) }
	}, schedtest.Options{})
	if outcomes != [3]bool{true, true, true} {
		t.Fatal(outcomes)
	}
}

// TestSimultaneousCallbacks checks that callbacks due together can run in
// either order before the later deadline.
func TestSimultaneousCallbacks(t *testing.T) {
	orders := map[string]bool{}
	var order string
	schedtest.Search(t, func(r *schedtest.Run) {
		order = ""
		for _, label := range []string{"a", "b"} {
			r.AfterFunc(label, time.Second, func(*schedtest.Actor) { order += label })
		}
		r.AfterFunc("c", 2*time.Second, func(*schedtest.Actor) { order += "c" })
		r.State = func(s *schedtest.State) { s.String(order) }
	}, schedtest.Options{Trace: func(_ []schedtest.Choice) { orders[order] = true }})
	if !orders["abc"] || !orders["bac"] {
		t.Fatal(orders)
	}
}
