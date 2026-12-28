package initializers

import (
	"strings"
	"sync"
	"testing"

	st "github.com/loov/schedtest"
)

var initial = 2
var pool sync.Pool

func init()    { initial++ }
func one() any { x := 1; return &x }
func two() any { x := 2; return &x }

func useGlobal(s *st.Scenario) {
	initial++
	s.Go("choices", func(a *st.Actor) { a.Choose("pick", initial) })
}

func usePool(s *st.Scenario) {
	s.Go("pool", func(a *st.Actor) {
		p := pool.Get().(*int)
		*p = 3
		pool.Put(p)
		a.Choose("pick", *pool.Get().(*int))
	})
}

func TestInitializers(t *testing.T) {
	fresh := st.ModelConfig{FreshGlobals: true}
	first := st.ModelConfig{Pools: map[string]string{"initializers.pool": st.Replacement(one)}}
	second := st.ModelConfig{Pools: map[string]string{"initializers.pool": st.Replacement(two)}}
	st.RunTestWithVariants(t, []st.ModelConfig{fresh, first, second}, func(t *testing.T) {
		initial = 17
		defer func() { initial = 3 }()
		for range 2 {
			if got := fresh.Check(t, useGlobal, st.Options{}); !got.Complete || got.Runs != 4 || initial != 17 {
				t.Fatal(got, initial)
			}
		}
		for i, cfg := range []st.ModelConfig{first, second} {
			for _, reuse := range []bool{false, true, false} {
				cfg.ReusePools = reuse
				want := i + 1
				if reuse {
					want = 3
				}
				if got := cfg.Check(t, usePool, st.Options{}); !got.Complete || got.Runs != want {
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
