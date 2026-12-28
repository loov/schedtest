package indexmem

import (
	"errors"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func TestSharedCases(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
			cfg := st.ModelConfig{SharedMemory: true, Mode: mode}
			for _, n := range []int{2, 3, 1} {
				a, err := st.CompileCaseWithConfig(cfg, n, Scalar)
				if err != nil {
					t.Fatal(mode, n, err)
				}
				b, err := st.CompileCaseWithConfig(cfg, [2]int{4, n}, Pair)
				if err != nil {
					t.Fatal(mode, n, err)
				}
				for _, m := range []st.Machine[st.ModelState]{a, b} {
					got, err := m.Explore(st.Options{Exhaustive: true})
					if n == 3 {
						f, ok := errors.AsType[*st.Failure](err)
						if !ok || len(f.Path) != 6 {
							t.Fatal(mode, n, err)
						}
						if _, err := m.ReplayNative(t, f); err == nil || !strings.Contains(err.Error(), "SharedMemory") {
							t.Fatal(mode, n, err)
						}
					} else if err != nil || got.Runs != 20 || !got.Complete {
						t.Fatal(mode, n, got, err)
					}
				}
			}
			cfg.SharedMemory = false
			m, err := st.CompileCaseWithConfig(cfg, 2, Scalar)
			if err != nil {
				t.Fatal(mode, err)
			}
			if got := m.Search(t, st.Options{Exhaustive: true}); got.Runs != 2 {
				t.Fatal(mode, got)
			}
		}
	})
}
