package progress

import (
	"errors"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

// Only a reached write is misuse. The same predicate may be unused,
// return early, or try to write back the very value it just read.
func conditionalWrite(s *st.Scenario) {
	var n int
	s.Go("change", func(*st.Actor) { n++ })
	s.Predicate("check", func() bool {
		for range 2 {
			if n == 1 {
				p := &n
				alias := p
				assign(alias, *p)
			}
		}
		return true
	})
	s.Predicate("unchanged", func() bool { return n == 1 })
}

func writeCover(s *st.Scenario) {
	var n int
	s.Cover("wrote", func() bool { n++; return true })
	s.Go("change", func(*st.Actor) { n++ })
}

func writeEventually(s *st.Scenario) {
	var n int
	s.Eventually(func() bool { n++; return true })
	s.Go("change", func(*st.Actor) { n++ })
}

func TestModelReadOnly(t *testing.T) { checkReadOnly(t) }

func TestReadOnly(t *testing.T) { st.RunTest(t, checkReadOnly) }

func checkReadOnly(t *testing.T) {
	for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
		cfg := st.ModelConfig{Mode: mode}
		m, err := cfg.Compile(conditionalWrite)
		if err != nil {
			t.Fatal(mode, err)
		}
		if _, err := m.Explore(st.Options{}); err != nil {
			t.Fatal(mode, err)
		}
		var script st.Script
		script.Expect("check")
		script.Run("change")
		script.Expect("check")
		path, err := script.Resolve(m)
		if f, ok := errors.AsType[*st.Failure](err); !ok || f.Matches(f) || len(path) != 1 || !strings.Contains(err.Error(), "changed shared state") {
			t.Fatal(mode, path, err)
		}
		m.Initial = m.Resume(m.Initial, path[0])
		var after st.Script
		after.Expect("unchanged")
		if _, err := after.Resolve(m); err != nil {
			t.Fatal(mode, err)
		}
		for _, tc := range []struct {
			setup func(*st.Scenario)
			opts  st.Options
		}{
			{WriteTrigger, st.Options{}},
			{WriteResponse, st.Options{}},
			{writeEventually, st.Options{}},
			{writeCover, st.Options{OnCover: func(st.Witness) { t.Fatal("unexpected witness") }}},
		} {
			m, err := cfg.Compile(tc.setup)
			if err != nil {
				t.Fatal(mode, err)
			}
			if _, err := m.Explore(tc.opts); err == nil || !strings.Contains(err.Error(), "changed shared state") {
				t.Fatal(mode, err)
			}
		}
	}
}
