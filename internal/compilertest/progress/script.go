package progress

import (
	"sync"

	"github.com/loov/schedtest"
)

func Publish(s *schedtest.Scenario) {
	n := 0
	s.Predicate("published", func() bool { return n == 1 })
	s.Cover("initial", func() bool { return n == 0 })
	s.Go("writer", func(a *schedtest.Actor) { n++; a.Step("writer"); n++ })
	s.Cover("finished", func() bool { return n == 2 })
}

func Workers(s *schedtest.Scenario, n int) {
	s.Go("dup", func(a *schedtest.Actor) {})
	s.Go("dup", func(a *schedtest.Actor) {})
	s.Group("worker", n, func(a *schedtest.Actor) { a.Choose("pick", 2) })
}

func Invalid(s *schedtest.Scenario) {
	s.Predicate("check", always)
	s.Cover("check", always)
	s.Go("", func(a *schedtest.Actor) {})
}

func Empty(s *schedtest.Scenario) {
	s.Cover("", always)
	s.Go("", func(a *schedtest.Actor) {})
}

func Dynamic(s *schedtest.Scenario, name string) {
	s.Predicate(name, always)
	s.Go("", func(a *schedtest.Actor) {})
}

func assign[T comparable](dst *T, v T) { *dst = v }

func Details(s *schedtest.Scenario) {
	var words [2]string
	var ready bool
	var count uint64
	s.Go("writer", func(a *schedtest.Actor) {
		p := &ready
		assign(p, true)
		words[1] = "ok\n"
		count += 1 << 63
		a.Step("pause")
	})
}

type changeRow struct {
	words [2]string
	count int
}
type changeBox struct {
	mu   sync.Mutex
	rows [2]changeRow
}

func recordChanges(s *schedtest.Scenario) {
	var box changeBox
	var done bool
	s.Go("writer", func(*schedtest.Actor) {
		box.mu.Lock()
		p := &box.rows[1]
		assign(&p.words[1], "ok\n")
		p.count = 2
		box.mu.Unlock()
		assign(&done, true)
	})
}
