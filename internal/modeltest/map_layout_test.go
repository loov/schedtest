package modeltest

import (
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

func TestMapKeyLayout(t *testing.T) {
	type key struct {
		_ [1]atomic.Uint32
		S string
		N int
	}
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("map", func(a *schedtest.Actor) {
			m := map[key]int{{}: 1, {S: "z", N: 1000000}: 2, {S: "z", N: 1}: 3}
			a.Step("keep keys")
			if m[key{S: "z", N: 1000000}] != 2 || m[key{S: "z", N: 1}] != 3 || m[key{}] != 1 {
				panic("wrong key")
			}
		})
	}, schedtest.Options{})
}
