package variants

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func equalHandle[T comparable](a, b T) bool { return a == b }

func handleSetup(t *testing.T) func(*schedtest.Scenario) {
	return func(s *schedtest.Scenario) {
		s.Go("helper", func(a *schedtest.Actor) {
			t.Helper()
			a.Choose("pick", count())
		})
	}
}

// A generated test driver passes its reporting handle through setup.
// The model recreates these bindings without reading the host closure.
func TestVariantHandles(t *testing.T) {
	alias := t
	var optional *testing.T
	direct := func(s *schedtest.Scenario) {
		s.Go("direct", func(a *schedtest.Actor) {
			for range 2 {
				if !equalHandle(alias, t) || &alias == &t || optional != nil {
					a.Fatal("wrong testing handle")
				}
			}
			a.Choose("pick", count())
		})
	}
	ambiguous := t
	if testing.Short() {
		ambiguous = nil
	}
	invalid := func(s *schedtest.Scenario) {
		s.Go("ambiguous", func(*schedtest.Actor) { ambiguous.Helper() })
	}
	n := count()
	captured := func(s *schedtest.Scenario) {
		s.Go("number", func(a *schedtest.Actor) { a.Choose("pick", n) })
	}
	edit := overlay("package variants\nfunc count() int { return 3 }\n")
	configs := []schedtest.ModelConfig{{FreshGlobals: true}, edit, {SharedMemory: true, Overlay: edit.Overlay}}
	schedtest.RunWithVariants(t, configs, func(t *testing.T) {
		for i, cfg := range configs {
			want := 3
			if i == 0 {
				want = 2
			}
			if got := cfg.Check(t, direct, schedtest.Options{}); !got.Complete || got.Runs != want {
				t.Fatalf("config %d: want %d runs, got %v", i, want, got)
			}
			for _, fn := range []func(*schedtest.Scenario){invalid, captured} {
				if _, err := cfg.Compile(fn); err == nil || !strings.Contains(err.Error(), "captured") {
					t.Fatalf("config %d: want capture error, got %v", i, err)
				}
			}
		}
	})
}

func TestVariantHandleHelper(t *testing.T) {
	setup := handleSetup(t)
	cfg := replace(three)
	schedtest.RunWithVariants(t, []schedtest.ModelConfig{cfg}, func(t *testing.T) {
		if got := cfg.Check(t, setup, schedtest.Options{}); !got.Complete || got.Runs != 3 {
			t.Fatal(got)
		}
	})
}
