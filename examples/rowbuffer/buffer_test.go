package rowbuffer

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

var expected = [rows][2]int{{10, 11}, {20, 21}, {30, 31}}

// TestNative runs the original sync.Cond methods. The first writer fills the
// ring and both readers wait for the missing column. Only the complete case
// starts the second writer, so a cancellation or timeout finds the first
// writer and both readers asleep.
func TestNative(t *testing.T) {
	for _, name := range []string{"complete", "cancelled", "timeout"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var b Buffer
				b.ready.L = &b.mu
				b.space.L = &b.mu
				var wg sync.WaitGroup
				wg.Go(b.Write)
				wg.Go(b.Read)
				wg.Go(b.Read)
				synctest.Wait()
				if b.written != [2]int{capacity, 0} {
					t.Fatal(b.written)
				}
				switch name {
				case "complete":
					wg.Go(b.Write)
				case "cancelled":
					b.Cancel()
				case "timeout":
					time.AfterFunc(time.Millisecond, b.Timeout)
				}
				wg.Wait()
				if name == "complete" {
					if b.output != expected || b.reason != "" {
						t.Fatal(b.output, b.reason)
					}
				} else if b.reason != name || b.next != 0 {
					t.Fatal(b.reason, b.next)
				}
			})
		})
	}
}
