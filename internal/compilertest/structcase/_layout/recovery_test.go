package structcase

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func TestRecoveredResult(t *testing.T) {
	t.Run("inline", func(t *testing.T) {
		checkRecoveredResult(t, fixed_RecoveredResult_machineSSA, func(s fixed_RecoveredResult_worldSSA) (int, int32) { return s.W0, s.W1 })
	})
	t.Run("frame", func(t *testing.T) {
		checkRecoveredResult(t, frame_RecoveredResult_machineSSA, func(s frame_RecoveredResult_worldSSA) (int, int32) { return s.W0, s.W1 })
	})
}

func recoverPaths[S comparable](t *testing.T, m st.Machine[S], fields func(S) (int, int32)) [][]st.Choice {
	t.Helper()
	var paths [][]st.Choice
	for exit := range 4 {
		s := m.Initial
		var path []st.Choice
		for i, want := range []string{"caller", "exit", "last", "atomic.StoreInt32"} {
			label, count := m.Offer(s, 0)
			if label != want || count != []int{1, 4, 1, 1}[i] {
				t.Fatal(exit, path, label, count)
			}
			c := st.Choice{Label: label}
			if i == 1 {
				c.Variant = exit
			}
			path = append(path, c)
			s = m.Resume(s, c)
			if m.Check(s) != nil {
				t.Fatal(path, m.Check(s))
			}
		}
		if _, n := m.Offer(s, 0); n != 0 {
			t.Fatal("continued after recovery", path)
		}
		if fields != nil {
			w0, w1 := fields(s)
			want := 0
			if exit == 2 {
				want = 7
			}
			if w0 != want || w1 != 1 {
				t.Fatal(exit, s)
			}
		}
		if _, err := m.Explore(st.Options{Schedule: st.Schedule(path)}); err != nil {
			t.Fatal(path, err)
		}
		paths = append(paths, path)
	}
	return paths
}

func checkRecoveredResult[S comparable](t *testing.T, fixed func() st.Machine[S], fields func(S) (int, int32)) {
	t.Helper()
	t.Run("compiled", func(t *testing.T) {
		m := fixed()
		recoverPaths(t, m, fields)
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionEntry, Verify: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
			got, err := m.Explore(opts)
			if err != nil || !got.Complete || opts.Exhaustive && got.Runs != 4 {
				t.Fatal(opts, got, err)
			}
		}
	})
	t.Run("compare", func(t *testing.T) {
		want := recoverPaths(t, fixed(), fields)
		for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
			m, err := st.ManagedFixture(cfg, RecoveredResult)
			if err != nil {
				t.Fatal(err)
			}
			got := recoverPaths(t, m, nil)
			if !slices.EqualFunc(got, want, slices.Equal[[]st.Choice]) {
				t.Fatal(got, want)
			}
		}
	})
}

func loopExits[S comparable](t *testing.T, m st.Machine[S]) error {
	t.Helper()
	var fault error
	for offset, labels := range [][]string{
		{"caller", "offset", "loop", "loop", "complete"},
		{"caller", "offset", "loop"},
		{"caller", "offset"},
	} {
		s := m.Initial
		var path []st.Choice
		for i, label := range labels {
			got, n := m.Offer(s, 0)
			c := st.Choice{Label: label}
			if i == 1 {
				c.Variant = offset
			}
			if label != got || c.Variant >= n || m.Check(s) != nil {
				t.Fatal(offset, path, got, n, m.Check(s))
			}
			path = append(path, c)
			s = m.Resume(s, c)
		}
		if _, n := m.Offer(s, 0); n != 0 {
			t.Fatal(offset, path, n)
		}
		_, err := m.Explore(st.Options{Schedule: st.Schedule(path)})
		if offset == 2 {
			f, ok := errors.AsType[*st.Failure](err)
			if !ok || !slices.Equal(f.Path, path) || f.Cause != m.Check(s) {
				t.Fatal(path, err)
			}
			if _, ok := errors.AsType[st.ModelPanic](f.Cause); !ok {
				t.Fatal(f)
			}
			fault = f.Cause
		} else if err != nil || m.Check(s) != nil {
			t.Fatal(path, err, m.Check(s))
		}
	}
	return fault
}

func TestRecoveryLoop(t *testing.T) {
	want := loopExits(t, fixed_RecoveryLoop_machineSSA())
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := st.ManagedFixture(cfg, RecoveryLoop)
		if err != nil {
			t.Fatal(err)
		}
		if got := loopExits(t, m); got != want {
			t.Fatal(got, want)
		}
	}
}
