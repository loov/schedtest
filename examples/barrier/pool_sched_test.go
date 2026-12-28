package barrier

import (
	"testing"

	"github.com/loov/schedtest"
)

// Batch starts the pool with two outstanding jobs. A reporter that
// passes Wait must see both jobs and exactly one output initialization.
func Batch(s *schedtest.Scenario) {
	p := NewPool(2)
	s.Group("worker", 2, func(*schedtest.Actor) { p.Work() })
	s.Go("report", func(a *schedtest.Actor) {
		p.Report()
		if p.reported != 2 || p.opened != 1 {
			a.Fatal("partial report")
		}
	})
	s.Invariant(func() bool { return p.opened <= 1 })
}

func TestBatch(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		m, err := schedtest.Compile(Batch)
		if err != nil {
			t.Fatal(err)
		}
		copied := m.Search(t, schedtest.Options{})
		undo := m.Search(t, schedtest.Options{Compact: true, Audit: true})
		all := m.Search(t, schedtest.Options{Exhaustive: true})
		if copied != undo || !copied.Complete || copied.States != 52 || !all.Complete || all.Runs != 630 {
			t.Fatal(copied, undo, all)
		}
	})
}

func TestPool(t *testing.T) {
	p := NewPool(2)
	go p.Work()
	go p.Work()
	p.Report()
	if p.opened != 1 || p.reported != 2 {
		t.Fatal(p.opened, p.reported)
	}
}
