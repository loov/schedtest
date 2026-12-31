package leafdepth

import (
	"testing"

	"github.com/loov/schedtest"
)

// A direct scalar leaf after 31 or 32 nested calls must cost the same
// expansion depth whether or not a variant redirects it.
func original(n int) int { return n + 1 }
func selected(n int) int { return n + 2 }
func h1(n int) int       { return original(n) }
func h2(n int) int       { return h1(n) }
func h3(n int) int       { return h2(n) }
func h4(n int) int       { return h3(n) }
func h5(n int) int       { return h4(n) }
func h6(n int) int       { return h5(n) }
func h7(n int) int       { return h6(n) }
func h8(n int) int       { return h7(n) }
func h9(n int) int       { return h8(n) }
func h10(n int) int      { return h9(n) }
func h11(n int) int      { return h10(n) }
func h12(n int) int      { return h11(n) }
func h13(n int) int      { return h12(n) }
func h14(n int) int      { return h13(n) }
func h15(n int) int      { return h14(n) }
func h16(n int) int      { return h15(n) }
func h17(n int) int      { return h16(n) }
func h18(n int) int      { return h17(n) }
func h19(n int) int      { return h18(n) }
func h20(n int) int      { return h19(n) }
func h21(n int) int      { return h20(n) }
func h22(n int) int      { return h21(n) }
func h23(n int) int      { return h22(n) }
func h24(n int) int      { return h23(n) }
func h25(n int) int      { return h24(n) }
func h26(n int) int      { return h25(n) }
func h27(n int) int      { return h26(n) }
func h28(n int) int      { return h27(n) }
func h29(n int) int      { return h28(n) }
func h30(n int) int      { return h29(n) }
func h31(n int) int      { return h30(n) }
func h32(n int) int      { return h31(n) }

func shallow(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) { a.Choose("pick", h31(1)) })
}

func deep(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) { a.Choose("pick", h32(1)) })
}

func TestDepth(t *testing.T) {
	cfg := schedtest.ModelConfig{Replace: map[string]string{"leafdepth.original": schedtest.Replacement(selected)}}
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg}, func(t *testing.T) {
		for _, setup := range []func(*schedtest.Scenario){shallow, deep} {
			for _, limit := range []int{0, 10000} {
				cfg.MaxInstructions = limit
				if got := cfg.Check(t, setup, schedtest.Options{}); !got.Complete || got.Runs != 3 {
					t.Fatalf("limit %d: %+v", limit, got)
				}
			}
		}
	})
}
