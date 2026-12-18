package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

// TestWaiters checks notification order and the panics for misuse.
func TestWaiters(t *testing.T) {
	var m LockState
	var w Waiters
	for _, id := range []int{1, 3, 5} {
		m.Lock()
		w.Wait(&m, id)
	}
	if w.Ready(m, 3) != 0 || w.Ready(m, 0) != 1 {
		t.Fatal(w)
	}
	m.Lock()
	if w.Count(m) != 3 {
		t.Fatal(w.Count(m))
	}
	w.Signal(m, 1)
	if !w.Contains(1) || w.Contains(3) || !w.Contains(5) {
		t.Fatalf("%b", w)
	}
	w.Swap(1, 2)
	if w.Contains(1) || !w.Contains(2) {
		t.Fatalf("%b", w)
	}
	w.Broadcast(m)
	if w != 0 {
		t.Fatalf("%b", w)
	}

	panics := func(name, want string, f func()) {
		t.Helper()
		defer func() {
			if got := recover(); got == nil || !strings.Contains(fmt.Sprint(got), want) {
				t.Errorf("%s: got %v, want %q", name, got, want)
			}
		}()
		f()
	}
	free := LockState(false)
	panics("count", "Count requires", func() { w.Count(free) })
	panics("signal", "Signal requires", func() { w.Signal(free, 0) })
	panics("broadcast", "Broadcast requires", func() { w.Broadcast(free) })
	w.Signal(m, 0)
	if w != 0 {
		t.Fatalf("signal with no waiters: %b", w)
	}
	w.Wait(&m, 2)
	m.Lock()
	panics("pick", "no waiter", func() { w.Signal(m, 1) })
	panics("wait", "actor 64", func() { held := LockState(true); w.Wait(&held, 64) })
	panics("contains", "actor -1", func() { w.Contains(-1) })
}
