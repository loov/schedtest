package structcase

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func TestDeferredBounds(t *testing.T) {
	t.Run("inline", func(t *testing.T) {
		checkDeferredBounds(t, fixed_DeferredBounds_machineSSA, func(s fixed_DeferredBounds_worldSSA) int { return s.W0 })
	})
	t.Run("frame", func(t *testing.T) {
		checkDeferredBounds(t, frame_DeferredBounds_machineSSA, func(s frame_DeferredBounds_worldSSA) int { return s.W0 })
	})
}

func boundsPaths(yield func([]st.Choice, int) bool) {
	for slot := range 4 {
		for delta := range 2 {
			path := []st.Choice{
				{Label: "caller"},
				{Label: "slot", Variant: slot},
				{Label: "index"},
				{Label: "delta", Variant: delta},
				{Label: "finish"},
			}
			want := 0
			if slot == 1 {
				want = 2 * (9 + delta)
			}
			if !yield(path, want) {
				return
			}
		}
	}
}

func replayBounds[S comparable](t *testing.T, m st.Machine[S], path []st.Choice, want int) error {
	t.Helper()
	_, err := m.Explore(st.Options{Schedule: st.Schedule(path)})
	if want != 0 {
		if err != nil {
			t.Fatal(path, err)
		}
		return nil
	}
	f, ok := errors.AsType[*st.Failure](err)
	if !ok || !slices.Equal(f.Path, path) {
		t.Fatal(path, err)
	}
	p, ok := errors.AsType[st.ModelPanic](f.Cause)
	if !ok {
		t.Fatal(path, f.Cause)
	}
	return p
}

func checkDeferredBounds[S comparable](t *testing.T, fixed func() st.Machine[S], result func(S) int) {
	t.Helper()
	t.Run("compiled", func(t *testing.T) {
		m := fixed()
		_, err := m.Explore(st.Options{Compact: true, Audit: true})
		if _, ok := errors.AsType[st.ModelPanic](err); !ok {
			t.Fatal("missed bounds panic", err)
		}
		counts := [...]int{1, 4, 1, 2, 1}
		saved := map[S]error{}
		for path, want := range boundsPaths {
			s := m.Initial
			fault := replayBounds(t, m, path, want)
			for i, c := range path {
				label, count := m.Offer(s, 0)
				if label != c.Label || count != counts[i] || result(s) != 0 || m.Check(s) != nil {
					t.Fatal(path, c, label, count, s)
				}
				if i == len(path)-1 {
					if old, ok := saved[s]; ok && old != fault {
						t.Fatal("merged pending faults", old, fault)
					}
					saved[s] = fault
				}
				next := m.Resume(s, c)
				if next != m.Resume(s, c) {
					t.Fatal("unstable resume", path, c)
				}
				s = next
			}
			if _, n := m.Offer(s, 0); n != 0 || result(s) != want || m.Check(s) != fault {
				t.Fatal(path, s, want, fault)
			}
		}
		// Restore each snapshot after all the other indices have run.
		for s, fault := range saved {
			if got := m.Check(m.Resume(s, st.Choice{Label: "finish"})); got != fault {
				t.Fatal("changed pending fault", got, fault)
			}
		}
	})
	t.Run("compare", func(t *testing.T) {
		f := fixed()
		for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
			m, err := st.ManagedFixture(cfg, DeferredBounds)
			if err != nil {
				t.Fatal(err)
			}
			for path, result := range boundsPaths {
				// Compare the complete panic including its original site, index and length.
				if got, want := replayBounds(t, f, path, result), replayBounds(t, m, path, result); got != want {
					t.Fatalf("%v: %#v != %#v", path, got, want)
				}
			}
		}
	})
}
