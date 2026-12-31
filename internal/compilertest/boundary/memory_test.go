package boundary

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func sharedAlias(s *schedtest.Scenario) {
	data := []int{0, 0}
	tail := data[1:]
	s.Go("left", func(a *schedtest.Actor) {
		if a.Choose("index", 2) == 0 {
			data[0]++
		} else {
			data[1]++
		}
	})
	s.Go("right", func(*schedtest.Actor) {
		tail[0]++
		panic("report writes")
	})
}

func sharedBump[T ~int](p *T) { *p++ }

func sharedDynamic(s *schedtest.Scenario) {
	data := []int{0, 0}
	tail := data[1:]
	s.Go("left", func(a *schedtest.Actor) {
		i := a.Choose("index", 2)
		sharedBump(&data[i])
	})
	s.Go("right", func(*schedtest.Actor) {
		tail[0]++
		panic("report writes")
	})
}

// Both writes store 1. Only the second schedule writes the same word,
// and the last replay must not retain its overwritten-read diagnostic.
func TestSharedAliases(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, setup := range []func(*schedtest.Scenario){sharedAlias, sharedDynamic} {
			for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
				m, err := (schedtest.ModelConfig{SharedMemory: true, Mode: mode}).Compile(setup)
				if err != nil {
					t.Fatal(mode, err)
				}
				for _, i := range []int{0, 1, 0} {
					path := []schedtest.Choice{
						{Label: "left"}, {Label: "index", Variant: i},
						{Label: "read"}, {Label: "read"},
						{Actor: 1, Label: "right"}, {Actor: 1, Label: "read"}, {Actor: 1, Label: "read"},
						{Label: "write"}, {Actor: 1, Label: "write"},
					}
					_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)})
					f, ok := errors.AsType[*schedtest.Failure](err)
					if !ok || len(f.Path) != len(path) || !strings.Contains(err.Error(), "report writes") || strings.Contains(f.Details, "overwritten at step") != (i == 1) {
						t.Fatal(mode, i, err)
					}
					if r, err := m.ReplayNative(t, f); err == nil || r.Native != nil || !strings.Contains(err.Error(), "SharedMemory") {
						t.Fatal(mode, r, err)
					}
				}
			}
		}
	})
}

// A deferred release follows the write in the same step. The peer can
// then take and release the mutex in one step without changing its bit.
func sharedLock(s *schedtest.Scenario) {
	var n int
	var mu sync.Mutex
	s.Go("left", func(*schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		n++
	})
	s.Go("right", func(*schedtest.Actor) {
		mu.Lock()
		mu.Unlock()
		panic("report lock")
	})
}

func TestSharedLockHistory(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(sharedLock)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{Schedule: "0,0,1,0,0,1"})
		f, ok := errors.AsType[*schedtest.Failure](err)
		if !ok || len(f.Events) != 6 || !slices.Equal(f.Events[4].Causes, []int{4, 2}) || !slices.Equal(f.Events[5].Causes, []int{3, 5}) {
			t.Fatal(err)
		}
	})
}

func TestSharedIndexBounds(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := (schedtest.ModelConfig{SharedMemory: true, Mode: schedtest.ModelCompare}).Compile(func(s *schedtest.Scenario) {
			data := []int{0, 0}
			s.Go("writer", func(a *schedtest.Actor) {
				i := a.Choose("index", 4) - 1
				sharedBump(&data[i])
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range []int{0, 3} {
			path := []schedtest.Choice{{Label: "writer"}, {Label: "index", Variant: i}, {Label: "read"}}
			_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)})
			f, ok := errors.AsType[*schedtest.Failure](err)
			if !ok || len(f.Path) != len(path) || !strings.Contains(err.Error(), "index out of range") || !strings.Contains(err.Error(), "memory_test.go:") {
				t.Fatal(i, err)
			}
		}
	})
}

// Both arrays use offset zero. The access after the header changes
// conflicts with the right writer only if left loaded the old header.
func TestSharedReplacement(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := (schedtest.ModelConfig{SharedMemory: true, Mode: schedtest.ModelCompare}).Compile(func(s *schedtest.Scenario) {
			old := []int{0}
			next := []int{0}
			current := old
			s.Go("left", func(*schedtest.Actor) { sharedBump(&current[0]) })
			s.Go("right", func(*schedtest.Actor) {
				current = next
				old[0]++
				panic("report writes")
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, test := range []struct {
			path        string
			overwritten bool
		}{
			{"0,0,1,1,1,0,1,1,0,1", true},
			{"1,1,1,0,0,0,1,1,0,1", false},
		} {
			_, err = m.Explore(schedtest.Options{Schedule: test.path})
			f, ok := errors.AsType[*schedtest.Failure](err)
			if !ok || len(f.Path) != 10 || !strings.Contains(err.Error(), "report writes") || strings.Contains(f.Details, "overwritten at step") != test.overwritten {
				t.Fatal(test, err)
			}
		}
	})
}

// No actor touches a heap cell. SharedMemory still needs its own
// registration, execution mode and replay policy.
func stepsOnly(s *schedtest.Scenario) {
	s.Go("left", func(a *schedtest.Actor) { a.Step("pause") })
}

func stepsOnlyCase(s *schedtest.Scenario, _ int) {
	s.Go("right", func(a *schedtest.Actor) { a.Step("pause") })
}

func TestSharedNoAccess(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			for _, shared := range []bool{false, true} {
				cfg := schedtest.ModelConfig{Mode: mode, SharedMemory: shared}
				m, err := cfg.Compile(stepsOnly)
				if err != nil {
					t.Fatal(cfg, err)
				}
				c, err := cfg.CompileCase(3, stepsOnlyCase)
				if err != nil {
					t.Fatal(cfg, err)
				}
				for _, machine := range []schedtest.Compiled{m, c} {
					got, err := machine.Explore(schedtest.Options{Exhaustive: true})
					if err != nil || !got.Complete || got.Runs != 1 || got.Steps != 2 {
						t.Fatal(cfg, got, err)
					}
				}
			}
		}
	})
}
