package boundary

import (
	"os"
	"testing"

	st "github.com/loov/schedtest"
)

// A one-shot search can use typed states directly. It still has to honor
// the same observers and model configuration as a reusable machine.
func TestBinding(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		checkReplayConfig(t)
		for _, tc := range []struct {
			cfg  st.ModelConfig
			opts st.Options
		}{
			{},
			{opts: st.Options{Compact: true, Audit: true}},
			{opts: st.Options{Symmetry: true, Verify: true}},
			{cfg: st.ModelConfig{SharedMemory: true}},
			{cfg: st.ModelConfig{Mode: st.ModelReference}},
			{cfg: st.ModelConfig{MaxInstructions: 10000}},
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

		setup := func(s *st.Scenario, n int) {
			s.Go("choose", func(a *st.Actor) { a.Choose("n", n) })
		}
		for _, n := range []int{2, 5, 2} {
			m, err := st.CompileCase(n, setup)
			if err != nil {
				t.Fatal(err)
			}
			want := m.Search(t, st.Options{})
			if got := st.CheckCase(t, n, setup, st.Options{}); got != want {
				t.Fatalf("CheckCase(%d) returned %+v, want %+v", n, got, want)
			}
			saved := &st.Checkpoint{ID: "choice"}
			checked := &st.Checkpoint{ID: "choice"}
			want = m.Search(t, st.Options{Checkpoint: saved})
			got := st.CheckCase(t, n, setup, st.Options{Checkpoint: checked})
			if got != want || !saved.Done() || !checked.Done() {
				t.Fatalf("CheckCase(%d) checkpoint returned %+v, want %+v", n, got, want)
			}
			observed := false
			st.CheckCase(t, n, setup, st.Options{Storage: func(st.StorageStats) { observed = true }})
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
		setup func(*st.Scenario)
		edit  func(st.ModelConfig)
	}{
		{"overlay", func(s *st.Scenario) {
			s.Go("pick", func(a *st.Actor) { panic(a.Choose("pick", 2)) })
		}, func(c st.ModelConfig) { c.Overlay["missing.go"] = []byte("package boundary") }},
		{"replace", func(s *st.Scenario) {
			s.Go("pick", func(a *st.Actor) { panic(a.Choose("pick", 3)) })
		}, func(c st.ModelConfig) { c.Replace["boundary.missing"] = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := st.ModelConfig{Overlay: map[string][]byte{}, Replace: map[string]string{}}
			m, err := cfg.Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			_, failure := m.Explore(st.Options{})
			if failure == nil {
				t.Fatal("missing panic")
			}
			tc.edit(cfg)
			if r, err := m.ReplayNative(t, failure); err != nil || !r.Reproduced {
				t.Error(r, err)
			}
			if _, err := (st.ModelConfig{MaxInstructions: 10000}).Compile(tc.setup); err != nil {
				t.Errorf("fresh managed compilation: %v", err)
			}
		})
	}
}

func TestInvalidBinding(t *testing.T) {
	if os.Getenv("BOUNDARY_NEGATIVE") == "" {
		t.Skip("exercised by TestRunInvalidBinding")
	}
	st.Run(t, func(t *testing.T) {
		st.CheckCase(t, nil, func(s *st.Scenario, n *int) {
			s.Go("increment", func(*st.Actor) { *n++ })
		}, st.Options{})
	})
}
