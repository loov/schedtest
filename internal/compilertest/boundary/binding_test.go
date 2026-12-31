package boundary

import (
	"testing"

	"github.com/loov/schedtest"
)

func count(s *schedtest.Scenario) {
	var n int
	s.Group("add", 2, func(a *schedtest.Actor) {
		old := n
		a.Step("pause")
		n = old + 1
	})
	s.Invariant(func() bool { return n <= 2 })
}

// A one-shot search can use typed states directly. It still has to honor
// the same observers and model configuration as a reusable machine.
func TestBinding(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		checkReplayConfig(t)
		for _, tc := range []struct {
			cfg  schedtest.ModelConfig
			opts schedtest.Options
		}{
			{},
			{opts: schedtest.Options{Compact: true, Audit: true}},
			{opts: schedtest.Options{Symmetry: true, Verify: true}},
			{cfg: schedtest.ModelConfig{SharedMemory: true}},
			{cfg: schedtest.ModelConfig{Mode: schedtest.ModelReference}},
			{cfg: schedtest.ModelConfig{MaxInstructions: 10000}},
		} {
			m, err := tc.cfg.Compile(count)
			if err != nil {
				t.Fatal(err)
			}
			want := m.Search(t, tc.opts)
			if got := tc.cfg.Check(t, count, tc.opts); got != want {
				t.Fatalf("Check returned %+v, want %+v", got, want)
			}
		}

		setup := func(s *schedtest.Scenario, n int) {
			s.Go("choose", func(a *schedtest.Actor) { a.Choose("n", n) })
		}
		for _, n := range []int{2, 5, 2} {
			m, err := schedtest.CompileCase(n, setup)
			if err != nil {
				t.Fatal(err)
			}
			want := m.Search(t, schedtest.Options{})
			if got := schedtest.CheckCase(t, n, setup, schedtest.Options{}); got != want {
				t.Fatalf("CheckCase(%d) returned %+v, want %+v", n, got, want)
			}
			saved := &schedtest.Checkpoint{ID: "choice"}
			for chunks := 0; !saved.Done(); chunks++ {
				if chunks > n {
					t.Fatalf("CompileCase(%d) failed to finish", n)
				}
				m.Search(t, schedtest.Options{Checkpoint: saved, MaxRuns: 1})
				if chunks == 0 && saved.Done() {
					t.Fatalf("CompileCase(%d) did not pause after one run", n)
				}
			}
			observed := false
			schedtest.CheckCase(t, n, setup, schedtest.Options{Storage: func(schedtest.StorageStats) { observed = true }})
			if !observed {
				t.Error("CheckCase skipped storage accounting")
			}
		}
	})
}

// A dynamic panic needs managed replay after the typed machine has
// finished its search. Editing a caller's empty maps in the meantime
// must not select a different source or poison later compilations.
func checkReplayConfig(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*schedtest.Scenario)
		edit  func(schedtest.ModelConfig)
	}{
		{"overlay", func(s *schedtest.Scenario) {
			s.Go("pick", func(a *schedtest.Actor) { panic(a.Choose("pick", 2)) })
		}, func(c schedtest.ModelConfig) { c.Overlay["missing.go"] = []byte("package boundary") }},
		{"replace", func(s *schedtest.Scenario) {
			s.Go("pick", func(a *schedtest.Actor) { panic(a.Choose("pick", 3)) })
		}, func(c schedtest.ModelConfig) { c.Replace["boundary.missing"] = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := schedtest.ModelConfig{Overlay: map[string][]byte{}, Replace: map[string]string{}}
			m, err := cfg.Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			_, failure := m.Explore(schedtest.Options{})
			if failure == nil {
				t.Fatal("missing panic")
			}
			tc.edit(cfg)
			if r, err := m.ReplayNative(t, failure); err != nil || !r.Reproduced {
				t.Error(r, err)
			}
			if _, err := (schedtest.ModelConfig{MaxInstructions: 10000}).Compile(tc.setup); err != nil {
				t.Errorf("fresh managed compilation: %v", err)
			}
		})
	}
}
