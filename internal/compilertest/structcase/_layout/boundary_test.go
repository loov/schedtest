package structcase

import (
	"errors"
	"slices"
	"testing"
	"unsafe"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/search/visited"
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
			size                uintptr
		}{
			{"pair", DeferredPair, 61, 61, 16, unsafe.Sizeof(snapshot_DeferredPair_worldSSA{})},
			{"element", DeferredElement, 60, 100, 42, unsafe.Sizeof(snapshot_DeferredElement_worldSSA{})},
			{"receive", DeferredReceive, 15, 23, 9, unsafe.Sizeof(snapshot_DeferredReceive_worldSSA{})},
			{"sum", DeepSum, 18, 18, 1, unsafe.Sizeof(snapshot_DeepSum_worldSSA{})},
			{"tree", DeepTree, 66, 66, 1, unsafe.Sizeof(snapshot_DeepTree_worldSSA{})},
			{"roots", StackTreeRoots, 84, 144, 62, unsafe.Sizeof(snapshot_StackTreeRoots_worldSSA{})},
			{"deep-roots", DeepTreeRoots, 34, 34, 1, unsafe.Sizeof(snapshot_DeepTreeRoots_worldSSA{})},
			{"silent-root", SilentRoot, 6, 7, 3, unsafe.Sizeof(snapshot_SilentRoot_worldSSA{})},
			{"exits", MixedExitDepths, 38, 63, 29, unsafe.Sizeof(snapshot_MixedExitDepths_worldSSA{})},
			{"tuple", PointerResults, 32, 38, 10, unsafe.Sizeof(snapshot_PointerResults_worldSSA{})},
			{"trees", Trees, 5, 5, 1, unsafe.Sizeof(snapshot_Trees_worldSSA{})},
		} {
			t.Run(tc.name, func(t *testing.T) {
				st.Check(t, tc.setup, st.Options{Compact: true, Audit: true})
				m, err := st.Compile(tc.setup)
				if err != nil {
					t.Fatal(err)
				}
				// Small snapshots are stored in both directions. Wide ones
				// live in pages with one index slot per snapshot.
				want := 2*tc.size + unsafe.Sizeof(m.Initial)
				if tc.size > visited.MaxInlineKey {
					want = tc.size + unsafe.Sizeof(visited.Slot[st.ModelState]{})
				}
				if m.StorageBytes() != int64(want) {
					t.Fatalf("initial storage = %d, want %d", m.StorageBytes(), want)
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
