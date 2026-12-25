package modeltest

import (
	"math"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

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

func assertionKey(x any) (key runtime.TypeAssertionError) {
	defer func() { key = *recover().(*runtime.TypeAssertionError) }()
	_ = x.(string)
	return
}

// A previous path can intern the two keys in reverse order. A fresh
// replay must still see the same first key, including inside composites.
func TestInternedMapOrder(t *testing.T) {
	type nested[T comparable] struct {
		Tag string
		Key [1]T
	}
	for how := range 4 {
		var replay string
		for range 2 {
			m, err := schedtest.CompileCase(how, func(s *schedtest.Scenario, how int) {
				s.Go("range", func(a *schedtest.Actor) {
					now := time.Now()
					if a.Choose("warm", 2) == 0 {
						_ = now.Add(math.MaxInt64 - 1)
						_ = assertionKey(1)
						return
					}
					late := now.Add(math.MaxInt64)
					early := now.Add(math.MaxInt64 - 1)
					second := assertionKey(false)
					first := assertionKey(1)
					switch how {
					case 0:
						firstKey(map[time.Time]int{late: 2, early: 1})
					case 1:
						firstKey(map[nested[time.Time]]int{{"a", [1]time.Time{late}}: 2, {"a", [1]time.Time{early}}: 1})
					case 2:
						firstKey(map[runtime.TypeAssertionError]int{first: 1, second: 2})
					case 3:
						firstKey(map[nested[runtime.TypeAssertionError]]int{
							{"a", [1]runtime.TypeAssertionError{first}}:  1,
							{"a", [1]runtime.TypeAssertionError{second}}: 2,
						})
					}
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{Schedule: replay, Trace: func(p []schedtest.Choice) {
				if len(p) == 2 && p[1].Variant == 1 {
					replay = schedtest.Schedule(p)
				}
			}})
			if err != nil || replay == "" {
				t.Errorf("case %d path %s: %v", how, replay, err)
			}
		}
	}
}

func firstKey[T comparable](m map[T]int) {
	for _, v := range m {
		if v != 1 || len(m) != 2 {
			panic("wrong first key")
		}
		return
	}
	panic("empty map")
}
