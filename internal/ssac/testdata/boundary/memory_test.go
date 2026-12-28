package boundary

import (
	"errors"
	"strings"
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

// Both writes store 1. Only the second schedule writes the same word,
// and the last replay must not retain its overwritten-read diagnostic.
func TestSharedAliases(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
			m, err := (st.ModelConfig{SharedMemory: true, Mode: mode}).Compile(sharedAlias)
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
	})
}
