package setupglobal

import (
	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/boundary"
)

var (
	ready = true
	word  = "ready"
	count uint8
)

// The reads through p and through count must see the same cell.
// Neither the writes nor the choice can affect the host variables.
func Declared(s *st.Scenario) {
	count++
	s.Go("write", func(a *st.Actor) {
		increment(&count)
		a.Step("updated")
		word = "done"
		ready = false
	})
	s.Go("read", func(a *st.Actor) {
		a.Choose("seen", int(count))
	})
	s.Invariant(func() bool { return word == "done" || word == "ready" && ready })
}

var byInit int

func init() { setInit() }

func setInit() { byInit = 42 }

func FromInit(s *st.Scenario) {
	s.Go("read", func(a *st.Actor) { a.Choose("old", byInit) })
}

func Imported(s *st.Scenario) {
	s.Go("read", func(a *st.Actor) { a.Choose("old", boundary.Scale) })
}
