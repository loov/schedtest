package progress

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// Only a reached write is misuse. The same predicate may be unused,
// return early, or try to write back the very value it just read.
func conditionalWrite(s *schedtest.Scenario) {
	var n int
	s.Go("change", func(*schedtest.Actor) { n++ })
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

func writeCover(s *schedtest.Scenario) {
	var n int
	s.Cover("wrote", func() bool { n++; return true })
	s.Go("change", func(*schedtest.Actor) { n++ })
}

func writeEventually(s *schedtest.Scenario) {
	var n int
	s.Eventually(func() bool { n++; return true })
	s.Go("change", func(*schedtest.Actor) { n++ })
}

// A read-only check rejects a condition operation before it could
// release the mutex, block, or notify an actor.
func invalidConditions(s *schedtest.Scenario) {
	ready := sync.NewCond(new(sync.Mutex))
	var active bool
	s.Go("change", func(*schedtest.Actor) { active = true })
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

func TestReadOnly(t *testing.T) { schedtest.Run(t, checkReadOnly) }

func checkReadOnly(t *testing.T) {
	t.Helper()
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
		cfg := schedtest.ModelConfig{Mode: mode}
		m, err := cfg.Compile(conditionalWrite)
		if err != nil {
			t.Fatal(mode, err)
		}
		if _, err := m.Explore(schedtest.Options{}); err != nil {
			t.Fatal(mode, err)
		}
		var script schedtest.Script
		script.Expect("check")
		script.Run("change")
		script.Expect("check")
		path, err := script.Resolve(m)
		if f, ok := errors.AsType[*schedtest.Failure](err); !ok || f.Matches(f) || len(path) != 1 || !strings.Contains(err.Error(), "changed shared state") {
			t.Fatal(mode, path, err)
		}
		m.Initial = m.Resume(m.Initial, path[0])
		var after schedtest.Script
		after.Expect("unchanged")
		if _, err := after.Resolve(m); err != nil {
			t.Fatal(mode, err)
		}
		array, err := cfg.Compile(WriteArray)
		if err != nil {
			t.Fatal(mode, err)
		}
		var readArray schedtest.Script
		readArray.Expect("array")
		if path, err := readArray.Resolve(array); err == nil || len(path) != 0 || !strings.Contains(err.Error(), "changed shared state") {
			t.Fatal(mode, path, err)
		}
		cond, err := cfg.Compile(invalidConditions)
		if err != nil {
			t.Fatal(mode, err)
		}
		for _, name := range []string{"wait", "signal", "broadcast"} {
			var check schedtest.Script
			check.Expect(name)
			check.Run("change")
			check.Expect(name)
			path, err := check.Resolve(cond)
			if f, ok := errors.AsType[*schedtest.Failure](err); !ok || f.Matches(f) || len(path) != 1 || !strings.Contains(err.Error(), "condition operation in read-only check") {
				t.Fatal(mode, name, path, err)
			}
		}
		for _, tc := range []struct {
			setup func(*schedtest.Scenario)
			opts  schedtest.Options
		}{
			{WriteTrigger, schedtest.Options{}},
			{WriteResponse, schedtest.Options{}},
			{writeEventually, schedtest.Options{}},
			{writeCover, schedtest.Options{OnCover: func(schedtest.Witness) { t.Fatal("unexpected witness") }}},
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
