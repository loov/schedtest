package rowbuffer

import (
	"maps"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// Check both columns before the third row reuses the first slot.
func (b *Buffer) valid() bool {
	n := b.next
	if n < 0 || n > rows {
		return false
	}
	for col := 0; col < 2; col++ {
		end := b.written[col]
		if end < n || end > n+capacity || end > rows {
			return false
		}
		if n == 0 && end > 0 && b.data[0][col] != 10+col {
			return false
		}
		if n <= 1 && end > 1 && b.data[1][col] != 20+col {
			return false
		}
		if n <= 2 && end > 2 && b.data[0][col] != 30+col {
			return false
		}
		if n > 0 && b.output[0][col] != 10+col {
			return false
		}
		if n > 1 && b.output[1][col] != 20+col {
			return false
		}
		if n > 2 && b.output[2][col] != 30+col {
			return false
		}
		if b.reason != "" && end != b.stoppedWrites[col] {
			return false
		}
	}
	return b.reason == "" || n == b.stoppedAt && n < rows
}

func Transfer(s *schedtest.Scenario) {
	b := NewBuffer()
	s.Group("writer", 2, func(*schedtest.Actor) { b.Write() })
	s.Group("reader", 2, func(*schedtest.Actor) { b.Read() })
	s.Invariant(func() bool { return b.valid() })
	s.Predicate("done", func() bool { return b.next == rows })
}

func Interruptible(s *schedtest.Scenario) {
	b := NewBuffer()
	s.Group("writer", 2, func(*schedtest.Actor) { b.Write() })
	s.Group("reader", 2, func(*schedtest.Actor) { b.Read() })
	s.Go("cancel", func(*schedtest.Actor) { b.Cancel() })
	s.Go("timeout", func(*schedtest.Actor) { time.Sleep(time.Millisecond); b.Timeout() })
	s.Invariant(func() bool { return b.valid() })
	s.Predicate("done", func() bool { return b.next == rows })
	s.Predicate("cancelled", func() bool { return b.reason == "cancelled" })
	s.Predicate("timeout", func() bool { return b.reason == "timeout" })
	s.Predicate("one", func() bool { return b.next == 1 })
	s.Predicate("two", func() bool { return b.next == 2 })
	s.Predicate("full", func() bool { return b.next == 0 && b.written[0] == capacity && b.written[1] == 0 })
}

func predicate(t *testing.T, m schedtest.Compiled, name string) func(schedtest.ModelState) bool {
	t.Helper()
	fn, ok := schedtest.LookupPredicate(m, name)
	if !ok {
		t.Fatal("missing predicate", name)
	}
	return fn
}

func TestTransfer(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Transfer)
		if err != nil {
			t.Fatal(err)
		}
		done := predicate(t, m, "done")
		terminal := m.Terminal
		m.Terminal = func(s schedtest.ModelState) error {
			if err := terminal(s); err != nil {
				return err
			}
			if !done(s) {
				return schedtest.Violation("incomplete transfer")
			}
			return nil
		}
		full := m.Search(t, schedtest.Options{})
		undo := m.Search(t, schedtest.Options{Compact: true, Audit: true})
		if !full.Complete || full.States != 1387 || full.Steps != 4332 || undo != full {
			t.Fatal(full, undo)
		}
	})
}

type outcome struct {
	reason    string
	delivered int
}

// A successful transfer and either stop after zero, one or two rows
// must remain reachable under first-entry symmetry and rollback.
func TestInterruptible(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Interruptible)
		if err != nil {
			t.Fatal(err)
		}
		want := map[outcome]bool{{"", rows}: true}
		for _, reason := range []string{"cancelled", "timeout"} {
			for n := range rows {
				want[outcome{reason, n}] = true
			}
		}
		done, cancel, timeout := predicate(t, m, "done"), predicate(t, m, "cancelled"), predicate(t, m, "timeout")
		one, two := predicate(t, m, "one"), predicate(t, m, "two")
		search := func(m schedtest.Compiled, opts schedtest.Options) schedtest.Stats {
			seen := map[outcome]bool{}
			terminal := m.Terminal
			m.Terminal = func(s schedtest.ModelState) error {
				if err := terminal(s); err != nil {
					return err
				}
				var o outcome
				switch {
				case done(s):
					o.delivered = rows
				case cancel(s):
					o.reason = "cancelled"
				case timeout(s):
					o.reason = "timeout"
				default:
					return schedtest.Violation("incomplete transfer without a stop")
				}
				if one(s) {
					o.delivered = 1
				}
				if two(s) {
					o.delivered = 2
				}
				seen[o] = true
				return nil
			}
			got := m.Search(t, opts)
			if !got.Complete || !maps.Equal(seen, want) {
				t.Fatal(got, seen)
			}
			return got
		}
		full := search(m, schedtest.Options{})
		undo := search(m, schedtest.Options{Compact: true, Audit: true})
		reduced := search(m.Interchangeable(0, 2).Interchangeable(2, 2), schedtest.Options{Symmetry: true})
		if undo != full || reduced.States >= full.States {
			t.Fatal(full, undo, reduced)
		}
	})
}

// Leave the first writer and both readers waiting. The deadline
// expires before either contender acquires the lock.
func TestDeadlineRace(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Interruptible)
		if err != nil {
			t.Fatal(err)
		}
		for _, winner := range []string{"cancelled", "timeout"} {
			var script schedtest.Script
			script.Run("writer[0]")
			script.Run("reader[0]")
			script.Run("reader[1]")
			script.Expect("full")
			script.Run("timeout")
			script.Advance(time.Millisecond)
			script.Through("timeout", "wake")
			if winner == "cancelled" {
				script.Run("cancel")
				script.Run("timeout")
			} else {
				script.Run("timeout")
				script.Run("cancel")
			}
			script.Run("writer[0]")
			script.Run("reader[0]")
			script.Run("reader[1]")
			script.Run("writer[1]")
			script.Expect(winner)
			script.Expect("full")
			s := m.Initial
			for _, c := range script.Check(t, m) {
				if c.Actor < 0 {
					for _, a := range []int{0, 2, 3} {
						if label, n := m.Offer(s, a); label != "reacquire" || n != 0 {
							t.Fatal(a, label, n)
						}
					}
				}
				s = m.Resume(s, c)
			}
			if err := m.Terminal(s); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func BenchmarkInterruptible(b *testing.B) {
	schedtest.RunBenchmark(b, func(b *testing.B) {
		m, err := schedtest.Compile(Interruptible)
		if err != nil {
			b.Fatal(err)
		}
		for _, mode := range []string{"copy", "compact", "symmetry", "auto"} {
			b.Run(mode, func(b *testing.B) {
				current := m
				if mode == "symmetry" {
					current = m.Interchangeable(0, 2).Interchangeable(2, 2)
				}
				opts := schedtest.Options{Compact: mode == "compact", Symmetry: mode == "symmetry", Auto: mode == "auto"}
				b.ReportAllocs()
				for b.Loop() {
					if got := current.Search(b, opts); !got.Complete {
						b.Fatal(got)
					}
				}
			})
		}
	})
}
