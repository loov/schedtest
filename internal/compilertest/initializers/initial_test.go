package initializers

import (
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

var initial = 2
var pool sync.Pool

func init()    { initial++ }
func one() any { x := 1; return &x }
func two() any { x := 2; return &x }

func useGlobal(s *schedtest.Scenario) {
	initial++
	s.Go("choices", func(a *schedtest.Actor) { a.Choose("pick", initial) })
}

func usePool(s *schedtest.Scenario) {
	s.Go("pool", func(a *schedtest.Actor) {
		p := pool.Get().(*int)
		*p = 3
		pool.Put(p)
		a.Choose("pick", *pool.Get().(*int))
	})
}

func TestInitializers(t *testing.T) {
	fresh := schedtest.ModelConfig{FreshGlobals: true}
	first := schedtest.ModelConfig{Pools: map[string]string{"initializers.pool": schedtest.Replacement(one)}}
	second := schedtest.ModelConfig{Pools: map[string]string{"initializers.pool": schedtest.Replacement(two)}}
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{fresh, first, second}, func(t *testing.T) {
		initial = 17
		defer func() { initial = 3 }()
		for range 2 {
			if got := fresh.Check(t, useGlobal, schedtest.Options{}); !got.Complete || got.Runs != 4 || initial != 17 {
				t.Fatal(got, initial)
			}
		}
		for i, cfg := range []schedtest.ModelConfig{first, second} {
			for _, reuse := range []bool{false, true, false} {
				cfg.ReusePools = reuse
				want := i + 1
				if reuse {
					want = 3
				}
				if got := cfg.Check(t, usePool, schedtest.Options{}); !got.Complete || got.Runs != want {
					t.Fatal(i, reuse, got)
				}
			}
		}
		first.Pools["initializers.pool"] = ""
		if _, err := first.Compile(usePool); err == nil || !strings.Contains(err.Error(), "undeclared source variant") {
			t.Fatal(err)
		}
	})
}
