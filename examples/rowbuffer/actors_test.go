package rowbuffer

import (
	"fmt"
	"maps"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/loov/schedtest"
)

var expected = [rows][2]int{{10, 11}, {20, 21}, {30, 31}}

func check(b BufferSnapshot) error {
	if b.next < 0 || b.next > rows {
		return fmt.Errorf("invalid read cursor %d", b.next)
	}
	for col, n := range b.written {
		if n < b.next || n > b.next+capacity || n > rows {
			return fmt.Errorf("column %d at row %d, reader at %d", col, n, b.next)
		}
		for row := b.next; row < n; row++ {
			if b.data[row%capacity][col] != expected[row][col] {
				return fmt.Errorf("overwrote row %d column %d", row, col)
			}
		}
	}
	for i := range b.next {
		if b.output[i] != expected[i] {
			return fmt.Errorf("read row %d as %v", i, b.output[i])
		}
	}
	if b.reason != "" {
		if b.next != b.stoppedAt || b.written != b.stoppedWrites || b.next == rows {
			return fmt.Errorf("buffer changed after %s: %+v", b.reason, b)
		}
		if b.ready != 0 || b.space != 0 {
			return fmt.Errorf("waiters left after %s: ready=%b space=%b", b.reason, b.ready, b.space)
		}
	}
	return nil
}

func TestTransfer(t *testing.T) {
	m := NewTransfer()
	m.Check = func(s TransferState) error { return check(s.World) }
	terminal := m.Terminal
	m.Terminal = func(s TransferState) error {
		if err := terminal(s); err != nil {
			return err
		}
		if s.World.output != expected {
			return fmt.Errorf("incomplete transfer: %v", s.World.output)
		}
		return nil
	}
	compare(t, m)
}

func TestInterruptible(t *testing.T) {
	m := NewInterruptible()
	m.Check = func(s InterruptibleState) error { return check(s.World) }
	type outcome struct {
		reason    string
		delivered int
	}
	seen := map[outcome]bool{}
	terminal := m.Terminal
	m.Terminal = func(s InterruptibleState) error {
		if err := terminal(s); err != nil {
			return err
		}
		b := s.World
		if b.reason == "" && b.next != rows {
			return fmt.Errorf("short transfer: %v", b.output)
		}
		seen[outcome{b.reason, b.next}] = true
		return nil
	}
	full := compare(t, m)
	if !seen[outcome{"", rows}] {
		t.Fatal("no successful transfer")
	}
	for _, reason := range []string{"cancelled", "timeout"} {
		for n := range rows {
			if !seen[outcome{reason, n}] {
				t.Errorf("missed %s after %d rows", reason, n)
			}
		}
	}
	want := seen
	seen = map[outcome]bool{}
	reduced := schedtest.Test(t, m, schedtest.Symmetry)
	if !reduced.Complete || reduced.States >= full.States || !maps.Equal(seen, want) {
		t.Fatalf("symmetry reached %d states and outcomes %v, want %v", reduced.States, seen, want)
	}
}

func compare[S comparable](t *testing.T, m schedtest.Plan[S]) schedtest.Stats {
	t.Helper()
	full := schedtest.Test(t, m)
	compact := schedtest.Test(t, m, schedtest.Compact, schedtest.Audit)
	replay := schedtest.Test(t, m, schedtest.Replay, schedtest.Exact)
	if !full.Complete || full != compact || !replay.Complete || replay.Runs != full.Runs || replay.States != full.States {
		t.Fatalf("copied %+v, compact %+v, replay %+v", full, compact, replay)
	}
	t.Logf("%d paths, %d states, %d steps (%d with replay)", full.Runs, full.States, full.Steps, replay.Steps)
	return full
}

// One writer fills both slots and blocks. Both readers wait for the other
// column. After the clock advances, the callback still needs the mutex.
func TestDeadlineRace(t *testing.T) {
	const pending = "0,0,0,0,2,3,@1ms,5,"
	const drain = ",0,2,3,1,1"
	for _, tt := range []struct{ order, want string }{
		{"4,5", "cancelled"},
		{"5,4", "timeout"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			m := NewInterruptible()
			opts := schedtest.WithOptions(schedtest.Options{Schedule: pending + tt.order + drain})
			var got InterruptibleState
			blocked := false
			m.Check = func(s InterruptibleState) error {
				got = s
				if s.World.space != 0 && s.World.ready.Contains(2) && s.World.ready.Contains(3) {
					blocked = true
				}
				return check(s.World)
			}
			schedtest.Test(t, m, opts)
			want := got
			if !blocked || got.World.reason != tt.want || got.World.next != 0 || got.World.written != [2]int{capacity, 0} {
				t.Fatalf("unexpected result %+v", got.World)
			}
			if err := m.Terminal(got); err != nil {
				t.Fatal(err)
			}
			got = InterruptibleState{}
			schedtest.Test(t, m, opts, schedtest.Replay)
			if got != want {
				t.Fatalf("replayed %+v, want %+v", got, want)
			}
		})
	}
}

// Run the original methods with sync.Cond. Start the second writer last
// so both conditions have waiters when a stop arrives.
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

func BenchmarkTransfer(b *testing.B) {
	m := NewInterruptible()
	m.Check = func(s InterruptibleState) error { return check(s.World) }
	for _, mode := range []string{"copy", "compact", "symmetry", "auto"} {
		b.Run(mode, func(b *testing.B) {
			o := schedtest.Options{Compact: mode == "compact", Symmetry: mode == "symmetry", Auto: mode == "auto"}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := m.Explore(o); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
