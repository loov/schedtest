package indexmem

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestSharedCases(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			cfg := schedtest.ModelConfig{SharedMemory: true, Mode: mode}
			for _, n := range []int{2, 3, 1} {
				a, err := cfg.CompileCase(n, Scalar)
				if err != nil {
					t.Fatal(mode, n, err)
				}
				b, err := cfg.CompileCase([2]int{4, n}, Pair)
				if err != nil {
					t.Fatal(mode, n, err)
				}
				for _, m := range []schedtest.Compiled{a, b} {
					got, err := m.Explore(schedtest.Options{Exhaustive: true})
					if n == 3 {
						f, ok := errors.AsType[*schedtest.Failure](err)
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
			m, err := cfg.CompileCase(2, Scalar)
			if err != nil {
				t.Fatal(mode, err)
			}
			if got := m.Search(t, schedtest.Options{Exhaustive: true}); got.Runs != 2 {
				t.Fatal(mode, got)
			}
		}
	})
}

func TestSharedPointers(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		cfg := schedtest.ModelConfig{SharedMemory: true, Mode: schedtest.ModelCompare}
		for _, n := range []int{2, 3, 1} {
			input := Input{N: n, Limit: 4}
			m, err := cfg.CompileCase(&input, Fields)
			if err != nil {
				t.Fatal(n, err)
			}
			input.N = 8
			got, err := m.Explore(schedtest.Options{Exhaustive: true})
			if n == 3 {
				if _, ok := errors.AsType[schedtest.Violation](err); !ok {
					t.Fatal(n, err)
				}
			} else if err != nil || !got.Complete || got.Runs != 70 {
				t.Fatal(n, got, err)
			}
			if input.N != 8 {
				t.Fatal(input)
			}
		}
		if _, err := cfg.CompileCase((*Input)(nil), Fields); err == nil {
			t.Fatal("accepted nil pointer")
		}
	})
}
