package schedtest

import (
	"sync"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

// TestRecordingStandsAside checks that partial order records the steps of
// an interpreted machine only while the caller keeps the callbacks that the
// recording stands in for. A machine compiled from the same scenario has
// callbacks with the same code that capture another model.
func TestRecordingStandsAside(t *testing.T) {
	setup := func(s *Scenario, step int) {
		x := make([]int, 3)
		for i := range x {
			s.Go("add", func(a *Actor) { a.Step("add"); x[i] += step })
		}
	}
	compile := func(step int) modelMachine {
		m, err := CompileCase(step, setup)
		if err != nil {
			t.Fatal(err)
		}
		return modelMachine(m)
	}
	m, other := compile(1), compile(2)
	reduced := Options{Reduction: ReductionPartialOrder}
	full := m.Search(t, Options{})
	records := false
	record := search.TestingBindings(&m).RecordResume
	search.TestingBindings(&m).RecordResume = func(current modelMachine, rec *search.StepRecord) func(ModelState, Choice) ModelState {
		resume := record(current, rec)
		records = resume != nil
		return resume
	}
	if st := m.Search(t, reduced); !records || st.Steps >= full.Steps {
		t.Error("ordinary search does not record:", st, full)
	}

	// State IDs belong to one machine, so ignore what the other machine's
	// callbacks make of them.
	edited := m
	edited.Offer = other.Offer
	if edited.Explore(reduced); records {
		t.Error("recorded with a replaced Offer")
	}
	edited, records = m, true
	edited.Resume = other.Resume
	if edited.Explore(reduced); records {
		t.Error("recorded with a replaced Resume")
	}
	edited, records = m, true
	edited.Access = func(ModelState, int) search.Access { return search.Access{Unknown: true} }
	if st := edited.Search(t, reduced); records || st.Steps != full.Steps {
		t.Error("ignored a replaced Access:", st, full)
	}
}

func leaveReader[T ~int](mu *sync.RWMutex, count T) {
	for range count {
		mu.RLock()
	}
	whileRead(mu)
}

// A reader that exits becomes anonymous. A parked RUnlock loses one
// choice even though the number of readers does not change.
func TestReaderExitAccess(t *testing.T) {
	for _, shared := range []bool{false, true} {
		m, err := (ModelConfig{SharedMemory: shared}).Compile(func(s *Scenario) {
			var a, b sync.RWMutex
			a.RLock()
			b.RLock()
			s.Go("reader", func(actor *Actor) {
				leaveReader(&a, 2)
				leaveReader(&b, 1)
				actor.Step("held")
			})
			s.Go("first", func(*Actor) { a.RUnlock() })
			s.Go("second", func(*Actor) { defer b.RUnlock() })
			s.Go("other", func(*Actor) {})
		})
		if err != nil {
			t.Fatal(err)
		}
		s := m.Initial
		park := func(actor, variants int, gate string) Choice {
			t.Helper()
			for range 20 {
				label, n := m.Offer(s, actor)
				c := Choice{Actor: actor, Label: label}
				if label == gate && n == variants {
					return c
				}
				if n != 1 {
					t.Fatal(shared, actor, label, n)
				}
				s = m.Resume(s, c)
			}
			t.Fatal("did not reach", gate)
			return Choice{}
		}
		exit := park(0, 1, "held")
		first := park(1, 2, "RWMutex.RUnlock")
		second := park(2, 2, "RWMutex.RUnlock")
		record := func(c Choice) search.Access {
			rec := new(search.StepRecord)
			testBindings(&m).RecordResume(modelMachine(m), rec)(s, c)
			return rec.Access
		}
		before := m.Access(s, 0)
		after := m.Resume(s, exit)
		for _, c := range []Choice{first, second} {
			if _, n := m.Offer(after, c.Actor); n != 1 {
				t.Fatal("still named", c.Actor, n)
			}
			release := m.Access(s, c.Actor)
			if before.Write&release.Read == 0 {
				t.Fatal("missing ownership conflict", shared, c.Actor, before, release)
			}
			// SharedMemory uses public access sets for sleep sets.
			if !shared && search.Independent(record(exit), record(c)) {
				t.Fatal("missing recorded ownership conflict", c.Actor)
			}
		}
		if !search.Independent(before, m.Access(s, 3)) {
			t.Fatal("unrelated actor conflicts with exit")
		}
		for _, r := range []Reduction{ReductionNone, ReductionEntry, ReductionPartialOrder, ReductionDynamicOrder, ReductionDPOR} {
			if got, err := m.Explore(Options{Reduction: r, Verify: true}); err != nil || !got.Complete {
				t.Fatal(shared, r, got, err)
			}
		}
	}
}
