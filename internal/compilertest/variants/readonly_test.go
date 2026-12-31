package variants

import (
	"testing"

	"github.com/loov/schedtest"
)

type number struct{ n int }
type alias = number

func (n *number) size() int { return 1 }
func actual(n *alias) int   { return n.n }

func bind(s *schedtest.Scenario)       { panic("original setup helper") }
func redirected(s *schedtest.Scenario) { bind(s) }
func register(s *schedtest.Scenario) {
	var n alias
	s.Go("actor", func(a *schedtest.Actor) {
		for range 2 {
			n.n = read[int]()
		}
		a.Choose("pick", n.size())
	})
}
func read[T ~int]() T { return T(count()) }

func TestReadOnlyReplacements(t *testing.T) {
	cfg := schedtest.ModelConfig{Replace: map[string]string{
		"variants.bind":        schedtest.Replacement(register),
		"variants.count":       schedtest.Replacement(three),
		"variants.number.size": schedtest.Replacement(actual),
	}}
	shared := cfg
	shared.SharedMemory = true
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg, shared}, func(t *testing.T) {
		for _, c := range []schedtest.ModelConfig{cfg, shared} {
			for _, limit := range []int{0, 10000} {
				c.MaxInstructions = limit
				if got := c.Check(t, redirected, schedtest.Options{}); !got.Complete || got.Runs != 3 {
					t.Fatalf("shared %t, limit %d: %v", c.SharedMemory, limit, got)
				}
			}
		}
	})
}
