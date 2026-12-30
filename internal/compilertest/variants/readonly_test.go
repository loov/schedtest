package variants

import (
	"testing"

	st "github.com/loov/schedtest"
)

type number struct{ n int }
type alias = number

func (n *number) size() int { return 1 }
func actual(n *alias) int   { return n.n }

func bind(s *st.Scenario)       { panic("original setup helper") }
func redirected(s *st.Scenario) { bind(s) }
func register(s *st.Scenario) {
	var n alias
	s.Go("actor", func(a *st.Actor) {
		for range 2 {
			n.n = read[int]()
		}
		a.Choose("pick", n.size())
	})
}
func read[T ~int]() T { return T(count()) }

func TestReadOnlyReplacements(t *testing.T) {
	cfg := st.ModelConfig{Replace: map[string]string{
		"variants.bind":        st.Replacement(register),
		"variants.count":       st.Replacement(three),
		"variants.number.size": st.Replacement(actual),
	}}
	shared := cfg
	shared.SharedMemory = true
	st.RunWithVariants(t, []st.ModelConfig{cfg, shared}, func(t *testing.T) {
		for _, c := range []st.ModelConfig{cfg, shared} {
			for _, limit := range []int{0, 10000} {
				c.MaxInstructions = limit
				if got := c.Check(t, redirected, st.Options{}); !got.Complete || got.Runs != 3 {
					t.Fatalf("shared %t, limit %d: %v", c.SharedMemory, limit, got)
				}
			}
		}
	})
}
