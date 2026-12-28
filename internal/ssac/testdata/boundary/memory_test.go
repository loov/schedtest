package boundary

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	st "github.com/loov/schedtest"
)

func sharedAlias(s *st.Scenario) {
	data := []int{0, 0}
	tail := data[1:]
	s.Go("left", func(a *st.Actor) {
		if a.Choose("index", 2) == 0 {
			data[0]++
		} else {
			data[1]++
		}
	})
	s.Go("right", func(*st.Actor) {
		tail[0]++
		panic("report writes")
	})
}

func sharedBump[T ~int](p *T) { *p++ }

func sharedDynamic(s *st.Scenario) {
	data := []int{0, 0}
	tail := data[1:]
	s.Go("left", func(a *st.Actor) {
		i := a.Choose("index", 2)
		sharedBump(&data[i])
	})
	s.Go("right", func(*st.Actor) {
		tail[0]++
		panic("report writes")
	})
}

// Both writes store 1. Only the second schedule writes the same word,
// and the last replay must not retain its overwritten-read diagnostic.
func TestSharedAliases(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, setup := range []func(*st.Scenario){sharedAlias, sharedDynamic} {
			for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
				m, err := (st.ModelConfig{SharedMemory: true, Mode: mode}).Compile(setup)
				if err != nil {
					t.Fatal(mode, err)
				}
				for _, i := range []int{0, 1, 0} {
					path := []st.Choice{
						{Label: "left"}, {Label: "index", Variant: i},
						{Label: "read"}, {Label: "read"},
						{Actor: 1, Label: "right"}, {Actor: 1, Label: "read"}, {Actor: 1, Label: "read"},
						{Label: "write"}, {Actor: 1, Label: "write"},
					}
					_, err = m.Explore(st.Options{Schedule: st.Schedule(path)})
					f, ok := errors.AsType[*st.Failure](err)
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
func sharedLock(s *st.Scenario) {
	var n int
	var mu sync.Mutex
	s.Go("left", func(*st.Actor) {
		mu.Lock()
		defer mu.Unlock()
		n++
	})
	s.Go("right", func(*st.Actor) {
		mu.Lock()
		mu.Unlock()
		panic("report lock")
	})
}

func TestSharedLockHistory(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := (st.ModelConfig{SharedMemory: true}).Compile(sharedLock)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(st.Options{Schedule: "0,0,1,0,0,1"})
		f, ok := errors.AsType[*st.Failure](err)
		if !ok || len(f.Events) != 6 || !slices.Equal(f.Events[4].Causes, []int{4, 2}) || !slices.Equal(f.Events[5].Causes, []int{3, 5}) {
			t.Fatal(err)
		}
	})
}

func TestSharedIndexBounds(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := (st.ModelConfig{SharedMemory: true, Mode: st.ModelCompare}).Compile(func(s *st.Scenario) {
			data := []int{0, 0}
			s.Go("writer", func(a *st.Actor) {
				i := a.Choose("index", 4) - 1
				sharedBump(&data[i])
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range []int{0, 3} {
			path := []st.Choice{{Label: "writer"}, {Label: "index", Variant: i}, {Label: "read"}}
			_, err = m.Explore(st.Options{Schedule: st.Schedule(path)})
			f, ok := errors.AsType[*st.Failure](err)
			if !ok || len(f.Path) != len(path) || !strings.Contains(err.Error(), "index out of range") || !strings.Contains(err.Error(), "memory_test.go:") {
				t.Fatal(i, err)
			}
		}
	})
}
