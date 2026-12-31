package atomics

import (
	"sync/atomic"

	"github.com/loov/schedtest"
)

type flag = atomic.Int32

// The first two arms share an earlier store and differ in both
// arguments and stack depth. The last two reach the same pause with
// exactly the same pending calls and can still merge.
func ConditionalStores(s *schedtest.Scenario) {
	var n flag
	s.Go("write", func(a *schedtest.Actor) {
		defer n.Store(9)
		switch i := a.Choose("pick", 4); i {
		case 0:
			defer n.Store(int32(i + 1))
		case 1:
			defer n.Store(int32(i + 1))
			defer n.Store(3)
		case 2:
			a.Step("branch")
		}
		a.Step("wait")
		a.Step("again")
	})
	s.Go("read", func(a *schedtest.Actor) {
		switch n.Load() {
		case 0:
			a.Step("initial")
		case 1:
			a.Step("one")
		case 2:
			a.Step("two")
		case 3:
			a.Step("three")
		case 9:
			a.Step("last")
		default:
			panic("unknown store")
		}
	})
}

// A value arriving from different arms needs a phi. Copying its
// incoming edges with the tail would read an uninitialized operand.
func ConditionalPhi(s *schedtest.Scenario) {
	var n atomic.Int32
	s.Go("write", func(a *schedtest.Actor) {
		v := int32(0)
		if a.Choose("pick", 2) != 0 {
			defer n.Store(1)
			v = 2
		}
		n.Store(v)
	})
}
