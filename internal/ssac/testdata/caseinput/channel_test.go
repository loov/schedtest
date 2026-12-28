package caseinput

import (
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func TestModelPipeShared(t *testing.T) { checkPipeShared(t) }
func TestPipeShared(t *testing.T)      { st.RunTest(t, checkPipeShared) }

func checkPipeShared(t *testing.T) {
	for _, setup := range []func(*st.Scenario, *input){Pipe, Drain} {
		for _, n := range []int{0, 1, 2, 64} {
			m, err := st.CompileCaseWithConfig(st.ModelConfig{SharedMemory: true}, &input{Count: n, Limit: 12 + n}, setup)
			if err != nil {
				t.Fatal(n, err)
			}
			for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				if got, err := m.Explore(st.Options{Reduction: r, Verify: true}); err != nil || !got.Complete {
					t.Fatal(n, r, got, err)
				}
			}
		}
	}
}

func TestChannelSize(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, n := range []int{-1, 65} {
			if _, err := st.CompileCase(&input{Count: n}, Pipe); err == nil || !strings.Contains(err.Error(), "channel.go:") {
				t.Fatal(n, err)
			}
		}
		for _, n := range []uint64{64, 1 << 32, ^uint64(0)} {
			if _, err := st.CompileCase(n, Signals); err == nil || !strings.Contains(err.Error(), "channel.go:") {
				t.Fatal(n, err)
			}
		}
		for _, n := range []uint64{0, 63, 0} {
			m, err := st.CompileCase(n, Signals)
			if err != nil {
				t.Fatal(n, err)
			}
			if got, err := m.Explore(st.Options{Compact: true, Audit: true}); err != nil || !got.Complete {
				t.Fatal(n, got, err)
			}
		}
	})
}

func TestPrefillSize(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, n := range []int{0, 2, 1, 64, 3} {
			m, err := st.CompileCase(&input{Count: n}, Prefilled)
			if n < 2 {
				if err == nil || !strings.Contains(err.Error(), "channel.go:") {
					t.Fatal(n, err)
				}
				continue
			}
			if err != nil {
				t.Fatal(n, err)
			}
			if got, err := m.Explore(st.Options{Compact: true, Audit: true, Verify: true}); err != nil || !got.Complete {
				t.Fatal(n, got, err)
			}
		}
	})
}

func TestChannelAlias(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, shared := range []bool{false, true} {
			for _, n := range []int{0, 1, 64} {
				m, err := st.CompileCaseWithConfig(st.ModelConfig{SharedMemory: shared}, n, ChannelAlias)
				if err != nil {
					t.Fatal(shared, n, err)
				}
				for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
					if stats, err := m.Explore(opts); err != nil || !stats.Complete {
						t.Fatal(shared, n, opts, stats, err)
					}
				}
			}
		}
	})
}
