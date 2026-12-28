package selectcase

import (
	"testing"

	"github.com/loov/schedtest"
)

// expectAtEnd checks a named predicate at the end of each path.
// Starting the script at the terminal state avoids replaying its steps.
func expectAtEnd(t *testing.T, m schedtest.Machine[schedtest.ModelState], name string, opts schedtest.Options) {
	t.Helper()
	done := false
	var script schedtest.Script
	script.Expect(name)
	checked := m
	checked.Terminal = func(s schedtest.ModelState) error {
		if err := m.Terminal(s); err != nil {
			return err
		}
		done = true
		view := m
		view.Initial = s
		_, err := script.Resolve(view)
		return err
	}
	checked.Search(t, opts)
	if opts.Schedule != "" && !done {
		t.Fatalf("schedule %s stopped before the terminal state", opts.Schedule)
	}
}

func compile(t *testing.T, setup func(*schedtest.Scenario)) schedtest.Machine[schedtest.ModelState] {
	t.Helper()
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestJobResult explores the competing cases. Each complete schedule
// must produce one outcome, even when both cases are ready.
func TestJobResult(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		expectAtEnd(t, compile(t, JobResult), "one result", schedtest.Options{Exhaustive: true})
	})
}

// TestJobResultAgainstGo compares each single-ready case with a native
// select. The script runs the matching actor before the waiter.
func TestJobResultAgainstGo(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		m := compile(t, JobResult)
		for _, deliver := range []bool{true, false} {
			data := make(chan int, 1)
			cancel := make(chan bool)
			var script schedtest.Script
			if deliver {
				data <- 7
				script.Run("worker")
			} else {
				close(cancel)
				script.Run("cancel")
			}
			script.Run("waiter")
			select {
			case <-data:
				script.Expect("delivered")
			case <-cancel:
				script.Expect("cancelled")
			}
			if _, err := script.Resolve(m); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// TestQueuedResult checks the sender's view of the one-slot buffer.
// With the waiter parked, variant 1 hands off the value immediately.
// Variant 0 buffers it until the waiter resumes.
func TestQueuedResult(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		m := compile(t, QueuedResult)
		for _, tc := range []struct{ schedule, want string }{
			{"0,1,1.1,0,2", "handoff"},
			{"0,1,1,2,0", "buffered"},
			{"0,2,0,1,1", "cancelled"},
		} {
			t.Run(tc.want, func(t *testing.T) {
				expectAtEnd(t, m, tc.want, schedtest.Options{Schedule: tc.schedule})
			})
		}
		full := m.Search(t, schedtest.Options{})
		if compact := m.Search(t, schedtest.Options{Compact: true, Audit: true}); compact != full {
			t.Fatal(compact, full)
		}
	})
}

func TestStream(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		expectAtEnd(t, compile(t, Stream), "in order", schedtest.Options{Verify: true})
	})
}
