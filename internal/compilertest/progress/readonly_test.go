package progress

import (
	"errors"
	"strings"
	"sync"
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

// A read-only check rejects a condition operation before it could
// release the mutex, block, or notify an actor.
func invalidConditions(s *st.Scenario) {
	ready := sync.NewCond(new(sync.Mutex))
	var active bool
	s.Go("change", func(*st.Actor) { active = true })
	s.Predicate("wait", func() bool {
		if active {
			ready.Wait()
		}
		return true
	})
	s.Predicate("signal", func() bool {
		if active {
			notify(ready, true)
		}
		return true
	})
	s.Predicate("broadcast", func() bool {
		if active {
			ready.Broadcast()
		}
		return true
	})
}

func notify[T ~bool](c *sync.Cond, enabled T) {
	alias := c
	if enabled {
		alias.Signal()
	}
}

func TestModelReadOnly(t *testing.T) { checkReadOnly(t) }

func TestReadOnly(t *testing.T) { st.Run(t, checkReadOnly) }

func checkReadOnly(t *testing.T) {
	t.Helper()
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
		array, err := cfg.Compile(WriteArray)
		if err != nil {
			t.Fatal(mode, err)
		}
		var readArray st.Script
		readArray.Expect("array")
		if path, err := readArray.Resolve(array); err == nil || len(path) != 0 || !strings.Contains(err.Error(), "changed shared state") {
			t.Fatal(mode, path, err)
		}
		cond, err := cfg.Compile(invalidConditions)
		if err != nil {
			t.Fatal(mode, err)
		}
		for _, name := range []string{"wait", "signal", "broadcast"} {
			var check st.Script
			check.Expect(name)
			check.Run("change")
			check.Expect(name)
			path, err := check.Resolve(cond)
			if f, ok := errors.AsType[*st.Failure](err); !ok || f.Matches(f) || len(path) != 1 || !strings.Contains(err.Error(), "condition operation in read-only check") {
				t.Fatal(mode, name, path, err)
			}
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
