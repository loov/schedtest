package signal

import (
	"testing"
	"testing/synctest"

	"github.com/loov/schedtest"
)

// Ready races the notification with the waiter entering its loop.
func Ready(s *schedtest.Scenario) {
	r := NewResult()
	s.Go("wait", func(a *schedtest.Actor) {
		r.Wait()
		if !r.Done {
			a.Fatal("wait returned before the result was ready")
		}
	})
	s.Go("set", func(*schedtest.Actor) { r.Set() })
}

// TestReady covers Set signalling before and after the waiter parks.
func TestReady(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		m, err := schedtest.Compile(Ready)
		if err != nil {
			t.Fatal(err)
		}
		full := m.Search(t, schedtest.Options{})
		compact := m.Search(t, schedtest.Options{Compact: true, Audit: true})
		all := m.Search(t, schedtest.Options{Exhaustive: true})
		if !full.Complete || full != compact || full.States != 12 || !all.Complete || all.Runs != 7 {
			t.Fatal(full, compact, all)
		}
	})
}

func TestNativeSignal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := NewResult()
		done := make(chan struct{})
		go func() {
			r.Wait()
			close(done)
		}()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("Wait returned before Set")
		default:
		}
		r.Set()
		<-done
	})
}
