package rowbuffer

import (
	"fmt"
	"maps"
	"testing"

	"github.com/loov/schedtest"
)

//go:generate go run ../../cmd/schedgen
//schedtest:scenario Transfer Buffer.Write*2 Buffer.Read*2
//schedtest:scenario Interruptible Buffer.Write*2 Buffer.Read*2 Buffer.Cancel Buffer.Timeout@1ms

// check checks the ring bounds, delivered rows and absence of progress or
// stranded waiters after a stop.
func check(b bufferSnapshot) error {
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

// TestTransfer checks that every completed transfer delivers the expected rows
// in order.
func TestTransfer(t *testing.T) {
	m := newTransfer()
	m.Check = func(s transferState) error { return check(s.World) }
	terminal := m.Terminal
	m.Terminal = func(s transferState) error {
		if err := terminal(s); err != nil {
			return err
		}
		if s.World.output != expected {
			return fmt.Errorf("incomplete transfer: %v", s.World.output)
		}
		return nil
	}
	full := m.Test(t, schedtest.Options{})
	compact := m.Test(t, schedtest.Options{Compact: true, Audit: true})
	replay := m.Replay(t, schedtest.Options{Exact: true})
	compareStats(t, full, compact, replay)
}

// TestInterruptible checks that cancellation and timeout can each win after
// every partial delivery and that reduction preserves those outcomes.
func TestInterruptible(t *testing.T) {
	m := newInterruptible()
	m.Check = func(s interruptibleState) error { return check(s.World) }
	// outcome pairs the first stop reason with the number of rows delivered.
	type outcome struct {
		reason    string
		delivered int
	}
	seen := map[outcome]bool{}
	terminal := m.Terminal
	m.Terminal = func(s interruptibleState) error {
		if err := terminal(s); err != nil {
			return err
		}
		b := s.World
		if b.reason == "" && b.next != rows {
			return fmt.Errorf("short transfer: %v", b.output)
		}
		if seen != nil {
			seen[outcome{b.reason, b.next}] = true
		}
		return nil
	}
	full := m.Test(t, schedtest.Options{})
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
	compact := m.Test(t, schedtest.Options{Compact: true, Audit: true})
	if !maps.Equal(seen, want) {
		t.Errorf("compact outcomes %v, want %v", seen, want)
	}
	seen = map[outcome]bool{}
	replay := m.Replay(t, schedtest.Options{Exact: true})
	if !maps.Equal(seen, want) {
		t.Errorf("replay outcomes %v, want %v", seen, want)
	}
	compareStats(t, full, compact, replay)

	seen = nil
	// Symmetry probes call Terminal too. Only count actual search paths.
	got := map[outcome]bool{}
	reduced := m.Test(t, schedtest.Options{Symmetry: true, Trace: func(path []schedtest.Choice) {
		s := m.Initial
		for _, c := range path {
			s = m.Resume(s, c)
		}
		if terminal(s) == nil {
			got[outcome{s.World.reason, s.World.next}] = true
		}
	}})
	if !reduced.Complete || reduced.States >= full.States || !maps.Equal(got, want) {
		t.Fatalf("symmetry reached %d states and outcomes %v, want %v", reduced.States, got, want)
	}
}

// compareStats checks copying, rollback and replay for the same transfer plan.
func compareStats(t *testing.T, full, compact, replay schedtest.Stats) {
	t.Helper()
	if !full.Complete || full != compact || !replay.Complete || replay.Runs != full.Runs || replay.States != full.States {
		t.Fatalf("copied %+v, compact %+v, replay %+v", full, compact, replay)
	}
	t.Logf("%d paths, %d states, %d steps (%d with replay)", full.Runs, full.States, full.Steps, replay.Steps)
}

// TestDeadlineRace blocks a writer and both readers, then races cancellation
// against a timer callback that still needs the mutex.
func TestDeadlineRace(t *testing.T) {
	const pending = "0,0,0,0,2,3,@1ms,5,"
	const drain = ",0,2,3,1,1"
	for _, tt := range []struct{ order, want string }{
		{"4,5", "cancelled"},
		{"5,4", "timeout"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			m := newInterruptible()
			opts := schedtest.Options{Schedule: pending + tt.order + drain}
			var got interruptibleState
			blocked := false
			m.Check = func(s interruptibleState) error {
				got = s
				if s.World.space != 0 && s.World.ready.Contains(2) && s.World.ready.Contains(3) {
					blocked = true
				}
				return check(s.World)
			}
			m.Test(t, opts)
			want := got
			if !blocked || got.World.reason != tt.want || got.World.next != 0 || got.World.written != [2]int{capacity, 0} {
				t.Fatalf("unexpected result %+v", got.World)
			}
			if err := m.Terminal(got); err != nil {
				t.Fatal(err)
			}
			got = interruptibleState{}
			m.Replay(t, opts)
			if got != want {
				t.Fatalf("replayed %+v, want %+v", got, want)
			}
		})
	}
}

// BenchmarkInterruptible measures the search modes on the interruptible
// transfer, which reuses a ring slot.
func BenchmarkInterruptible(b *testing.B) {
	m := newInterruptible()
	m.Check = func(s interruptibleState) error { return check(s.World) }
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
