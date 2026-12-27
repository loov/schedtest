package lanes

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestSharedPeers(t *testing.T) {
	checkShared(t, PeerOffset)
}

func TestCasePeers(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(PeerOffset)
		if err != nil {
			t.Fatal(err)
		}
		left, right := m.Access(m.Initial, 1), m.Access(m.Initial, 2)
		if left.Read&right.Write == 0 || right.Read&left.Write == 0 || left.Write&right.Write != 0 {
			t.Fatal("missing peer conflict", left, right)
		}
		for _, r := range []st.Reduction{st.ReductionNone, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
			opts := st.Options{Reduction: r, Verify: true}
			stats, err := m.Explore(opts)
			if err != nil || !stats.Complete {
				t.Fatal(opts, stats, err)
			}
		}
	})
}
