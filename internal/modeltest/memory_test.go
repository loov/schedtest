package modeltest

import (
	"errors"
	"fmt"
	"io"
	"os"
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
	t.Run("default", func(t *testing.T) {
		schedtest.Check(t, lostUpdate, schedtest.Options{})
	})
	for _, tc := range []struct {
		name string
		mode schedtest.ModelMode
	}{
		{"shared", schedtest.ModelOptimized},
		{"shared-reference", schedtest.ModelReference},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := schedtest.ModelConfig{SharedMemory: true, Mode: tc.mode}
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
		})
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

// mapCalls counts the methods that a mapCall can call.
const mapCalls = 10

// mapCall is an actor that calls one method. Its fields are bound by value,
// so reading them is no scheduling point.
type mapCall struct {
	*sync.Map
	call, id int
}

func (m mapCall) run(*schedtest.Actor) {
	id := m.id
	switch m.call {
	case 0:
		m.Load(0)
	case 1:
		m.Store(0, id)
	case 2:
		m.LoadOrStore(id, id)
	case 3:
		m.LoadAndDelete(0)
	case 4:
		m.Delete(0)
	case 5:
		m.Swap(id, id)
	case 6:
		m.CompareAndSwap(0, 9, id)
	case 7:
		m.CompareAndDelete(0, 9)
	case 8:
		m.Range(func(key, value any) bool { return true })
	case 9:
		m.Clear()
	}
}

// TestMapCallsSharedMemory checks that SharedMemory does not split a call of
// a sync.Map method, which Go runs as one operation. The model's code for
// the map has loads and stores of its own. Splitting them shows an actor a
// map that another one has half changed.
func TestMapCallsSharedMemory(t *testing.T) {
	for i := range mapCalls {
		for j := range i + 1 {
			for filled := range 2 {
				var states [2]int
				for k, shared := range []bool{false, true} {
					m, err := schedtest.CompileCaseWithConfig(schedtest.ModelConfig{SharedMemory: shared}, [3]int{i, j, filled}, func(s *schedtest.Scenario, c [3]int) {
						var m sync.Map
						if c[2] == 1 {
							m.Store(0, 9)
						}
						s.Go("x", mapCall{&m, c[0], 0}.run)
						s.Go("y", mapCall{&m, c[1], 1}.run)
					})
					if err != nil {
						t.Fatal(err)
					}
					st, err := m.Explore(schedtest.Options{})
					if err != nil {
						t.Errorf("calls %d and %d, filled %d, shared memory %v: %v", i, j, filled, shared, err)
					}
					states[k] = st.States
				}
				if states[0] != states[1] {
					t.Errorf("calls %d and %d, filled %d: %d states, %d with shared memory", i, j, filled, states[0], states[1])
				}
			}
		}
	}
}

// countedError has the methods that the model calls from its own code. Each
// one increments a shared word.
type countedError struct{ calls *int }

func (e countedError) Error() string { incrementWord(e.calls); return "counted" }
func (e countedError) Is(error) bool { incrementWord(e.calls); return true }
func (e countedError) As(any) bool   { incrementWord(e.calls); return true }
func (e countedError) Unwrap() error { incrementWord(e.calls); return nil }

// countedLock is a Locker whose Unlock increments a shared word and wakes
// the waiter that called it.
type countedLock struct {
	calls *int
	c     *sync.Cond
}

func (l *countedLock) Lock()   {}
func (l *countedLock) Unlock() { incrementWord(l.calls); l.c.Broadcast() }

// TestCallbacksSharedMemory checks that a function of the program keeps its
// scheduling points when the model's code for a library function calls it.
// Two actors increment one word in there, and one increment can get lost.
func TestCallbacksSharedMemory(t *testing.T) {
	for _, name := range []string{"Range", "OnceFunc", "OnceValue", "OnceValues", "Cond.Wait", "errors.Is", "errors.As", "errors.Unwrap", "fmt.Sprintf", "fmt.Errorf"} {
		m, err := schedtest.CompileCaseWithConfig(schedtest.ModelConfig{SharedMemory: true}, name, func(s *schedtest.Scenario, name string) {
			var count int
			var wg sync.WaitGroup
			wg.Add(2)
			for range 2 {
				var call func()
				err := countedError{&count}
				switch name {
				case "Range":
					m := new(sync.Map)
					m.Store(1, 1)
					call = func() { m.Range(func(any, any) bool { incrementWord(&count); return true }) }
				case "OnceFunc":
					call = sync.OnceFunc(func() { incrementWord(&count) })
				case "OnceValue":
					f := sync.OnceValue(func() int { incrementWord(&count); return 0 })
					call = func() { f() }
				case "OnceValues":
					f := sync.OnceValues(func() (int, int) { incrementWord(&count); return 0, 0 })
					call = func() { f() }
				case "Cond.Wait":
					l := &countedLock{calls: &count}
					l.c = sync.NewCond(l)
					call = func() { l.c.Wait() }
				case "errors.Is":
					call = func() { errors.Is(err, io.EOF) }
				case "errors.As":
					call = func() { errors.As(err, new(*os.PathError)) }
				case "errors.Unwrap":
					call = func() { errors.Unwrap(err) }
				case "fmt.Sprintf":
					call = func() { _ = fmt.Sprintf("%v", err) }
				case "fmt.Errorf":
					call = func() { _ = fmt.Errorf("%w", err) }
				}
				s.Go("call", func(*schedtest.Actor) { call(); wg.Done() })
			}
			s.Go("check", func(*schedtest.Actor) {
				wg.Wait()
				if count != 2 {
					panic("lost update")
				}
			})
		})
		if err != nil {
			t.Fatal(name, err)
		}
		if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "lost update") {
			t.Errorf("%s: want a lost update, got %v", name, err)
		}
	}
}

// TestBuilderSharedMemory checks that two actors can lose a write to a
// strings.Builder, which is not safe for concurrent use.
func TestBuilderSharedMemory(t *testing.T) {
	m, err := schedtest.ModelConfig{SharedMemory: true}.Compile(func(s *schedtest.Scenario) {
		var b strings.Builder
		var wg sync.WaitGroup
		wg.Add(2)
		s.Group("write", 2, func(*schedtest.Actor) { b.WriteByte('x'); wg.Done() })
		s.Go("check", func(*schedtest.Actor) {
			wg.Wait()
			if b.Len() != 2 {
				panic("lost write")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "lost write") {
		t.Errorf("want a lost write, got %v", err)
	}
}

// Reading the array must register a read of x[1] even though the
// element store and the whole-array store have different base addresses.
func TestAggregateOverwrite(t *testing.T) {
	m, err := (schedtest.ModelConfig{SharedMemory: true, Mode: schedtest.ModelCompare}).Compile(func(s *schedtest.Scenario) {
		var x [2]int
		read, wrote := make(chan bool), make(chan bool)
		s.Go("aggregate", func(*schedtest.Actor) {
			value := x
			read <- true
			<-wrote
			x = value
			panic("stop")
		})
		s.Go("element", func(*schedtest.Actor) { <-read; x[1] = 7; wrote <- true })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || !strings.Contains(f.Details, "overwritten at step") {
		t.Fatal(err)
	}
}
