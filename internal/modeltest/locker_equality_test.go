package modeltest

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type sliceLocker []int

func (sliceLocker) Lock()   {}
func (sliceLocker) Unlock() {}

func expectEqualityPanic(compare func() bool) {
	defer func() {
		if recover() == nil {
			panic("expected comparison panic")
		}
	}()
	compare()
}

func TestLockerEquality(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		var l sync.Locker = sliceLocker{1}
		s.Go("", func(*schedtest.Actor) {
			expectEqualityPanic(func() bool { return l == l })
			pair := [1]sync.Locker{l}
			expectEqualityPanic(func() bool { return pair == pair })
			type record struct {
				n int
				l sync.Locker
			}
			if l == nil || (record{0, l} == record{1, l}) {
				panic("short circuit")
			}
		})
	}, schedtest.Options{})
}
