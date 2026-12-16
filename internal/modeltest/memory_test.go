package modeltest

import (
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// incrementWord updates a word through a pointer passed across a call
// boundary.
func incrementWord(p *int) { *p++ }

// lostUpdate waits for two unsynchronized increments and rejects a missing
// write.
func lostUpdate(s *schedtest.Scenario) {
	var count int
	var wg sync.WaitGroup
	wg.Add(2)
	s.Group("incrementWord", 2, func(*schedtest.Actor) { incrementWord(&count); wg.Done() })
	s.Go("", func(*schedtest.Actor) {
		wg.Wait()
		if count != 2 {
			panic("lost update")
		}
	})
}

// TestSharedMemory exposes the lost increment in both runners and checks the
// diagnostic for the overwritten word.
func TestSharedMemory(t *testing.T) {
	schedtest.Check(t, lostUpdate, schedtest.Options{})
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference} {
		cfg := schedtest.ModelConfig{SharedMemory: true, Mode: mode}
		m, err := cfg.Compile(lostUpdate)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if err == nil || !strings.Contains(err.Error(), "lost update") {
			t.Fatal(err)
		}
		f := err.(*schedtest.Failure)
		chain := f.CausalChain(len(f.Events))
		if len(chain) == 0 || !strings.Contains(f.Details, "overwritten at step") {
			t.Fatal(f.Details, chain)
		}
	}
}

// TestProtectedMemory checks that a lock keeps shared accesses consistent with
// memory scheduling enabled.
func TestProtectedMemory(t *testing.T) {
	cfg := schedtest.ModelConfig{SharedMemory: true, Mode: schedtest.ModelCompare}
	cfg.Check(t, func(s *schedtest.Scenario) {
		data := make([]int, 1)
		var mu sync.Mutex
		s.Group("incrementWord", 2, func(*schedtest.Actor) {
			mu.Lock()
			n := data[0]
			incrementWord(&data[0])
			if data[0] != n+1 {
				panic("lost update")
			}
			mu.Unlock()
		})
	}, schedtest.Options{})
}
