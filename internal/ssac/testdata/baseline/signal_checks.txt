package signal

import (
	"testing"
	"testing/synctest"

	"github.com/loov/schedtest"
)

//go:generate go run ../../cmd/schedgen
//schedtest:scenario Ready Result.Wait Result.Set

// TestReady covers Set signalling before and after the waiter parks.
func TestReady(t *testing.T) {
	stats := newReady().Test(t, schedtest.Options{})
	if !stats.Complete {
		t.Fatal(stats)
	}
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
