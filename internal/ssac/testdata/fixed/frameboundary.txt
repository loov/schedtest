package structcase

import (
	"errors"
	"slices"
	"testing"
	"unsafe"

	st "github.com/loov/schedtest"
)

func TestFrameBoundary(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		t.Run("bounds", func(t *testing.T) { compareFault(t, DeferredBounds, "finish") })
		t.Run("divide", func(t *testing.T) { compareFault(t, DeferredDivide, "last") })
		for _, tc := range []struct {
			name  string
			setup func(*st.Scenario)
			runs  int
		}{
			{"recover", RecoveredResult, 4},
			{"recover-bool", RecoverBool, 16},
			{"recover-writes", RecoveryWrites, 4},
		} {
			t.Run(tc.name, func(t *testing.T) {
				for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
					m, err := (st.ModelConfig{Mode: mode}).Compile(tc.setup)
					if err != nil {
						t.Fatal(mode, err)
					}
					got, err := m.Explore(st.Options{Exhaustive: true})
					if err != nil || !got.Complete || got.Runs != tc.runs {
						t.Fatal(mode, got, err)
					}
				}
			})
		}
		for _, tc := range []struct {
			name                string
			setup               func(*st.Scenario)
			states, steps, runs int
			words               uintptr
		}{
			{"pair", DeferredPair, 61, 61, 16, 0},
			{"element", DeferredElement, 60, 100, 42, 0},
			{"receive", DeferredReceive, 15, 23, 9, 0},
			{"sum", DeepSum, 18, 18, 1, 7},
			{"tree", DeepTree, 66, 66, 1, 11 + 8/unsafe.Sizeof(int(0))},
			{"roots", StackTreeRoots, 84, 144, 62, 0},
			{"deep-roots", DeepTreeRoots, 34, 34, 1, 0},
			{"silent-root", SilentRoot, 6, 7, 3, 6 + 8/unsafe.Sizeof(int(0))},
			{"exits", MixedExitDepths, 38, 63, 29, 7},
			{"tuple", PointerResults, 32, 38, 10, 0},
			{"inline", Trees, 5, 5, 1, 5},
		} {
			t.Run(tc.name, func(t *testing.T) {
				st.Check(t, tc.setup, st.Options{Compact: true, Audit: true})
				m, err := st.Compile(tc.setup)
				if err != nil {
					t.Fatal(err)
				}
				// The ID view holds one copy in its table and one map
				// key per snapshot. DeepTree packs the actor PC and
				// six return PCs into eight bytes including padding.
				if tc.words != 0 && m.StorageBytes() != int64(2*tc.words*unsafe.Sizeof(int(0))+unsafe.Sizeof(m.Initial)) {
					t.Fatal("unexpected snapshot storage at registration", m.StorageBytes())
				}
				for _, opts := range []st.Options{{}, {Storage: func(st.StorageStats) {}}} {
					got, err := m.Explore(opts)
					if err != nil || !got.Complete || got.States != tc.states || got.Steps != tc.steps || got.Runs != tc.runs {
						t.Fatal(got, err)
					}
				}
				// Resume twice from each suspension. Both traversals
				// must retrieve the same state ID after interning.
				s := m.Initial
				for id := range m.Actors {
					for {
						label, n := m.Offer(s, id)
						if n == 0 {
							break
						}
						c := st.Choice{Actor: id, Label: label}
						next := m.Resume(s, c)
						if again := m.Resume(s, c); again != next || m.Check(next) != nil {
							t.Fatal("unstable return", s, c, next, again)
						}
						s = next
					}
				}
			})
		}
	})
}

// Replay the same failing prefix through both full-copy views. The
// tracked path must preserve the fault until the last cleanup step.
func compareFault(t *testing.T, setup func(*st.Scenario), last string) {
	t.Helper()
	var want *st.Failure
	var opts st.Options
	for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
		m, err := (st.ModelConfig{Mode: mode}).Compile(setup)
		if err != nil {
			t.Fatal(mode, err)
		}
		_, err = m.Explore(opts)
		got, ok := errors.AsType[*st.Failure](err)
		if !ok || len(got.Path) == 0 || got.Path[len(got.Path)-1].Label != last {
			t.Fatal(mode, err)
		}
		if _, ok := errors.AsType[st.ModelPanic](got.Cause); !ok {
			t.Fatal(mode, got.Cause)
		}
		if want == nil {
			want = got
			opts.Schedule = st.Schedule(want.Path)
		} else if !slices.Equal(got.Path, want.Path) || got.Cause != want.Cause {
			t.Fatal(mode, got, want)
		}
	}
}
