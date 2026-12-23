package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func recoverInnerPanic() (ok bool) {
	defer func() { ok = recover() != nil }()
	panic("inner panic")
}

func assertDuringPanic() {
	//schedtest:assert recoverInnerPanic()
	//schedtest:assert recover() == nil
}

func snapshotDuringPanic() {
	//schedtest:snapshot sawNilPanic = recover() == nil
	//schedtest:assert sawNilPanic
}

func recoverAfterAssert() {
	//schedtest:assert recover() == nil
	if recover() == nil {
		panic("missing panic")
	}
}

func TestContractRecover(t *testing.T) {
	t.Run("assert", func(t *testing.T) {
		checkRun(t, func(s *schedtest.Scenario) {
			s.Go("a", func(*schedtest.Actor) {
				defer assertDuringPanic()
				panic("outer panic")
			})
		}, "panic: outer panic")
	})
	t.Run("snapshot", func(t *testing.T) {
		checkRun(t, func(s *schedtest.Scenario) {
			s.Go("a", func(*schedtest.Actor) {
				defer snapshotDuringPanic()
				panic("outer panic")
			})
		}, "panic: outer panic")
	})
	t.Run("deferred recover", func(t *testing.T) {
		checkRun(t, func(s *schedtest.Scenario) {
			s.Go("a", func(*schedtest.Actor) {
				defer recoverAfterAssert()
				panic("outer panic")
			})
		}, "")
	})
}
