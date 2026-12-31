package modeltest

import (
	"runtime/trace"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

type taskSnapshot[T any] struct{ Tasks [2]T }

func TestTaskLayout(t *testing.T) {
	// The same checks must reach trace.Task through an alias inside an array.
	type alias = trace.Task
	for i, setup := range []func(*schedtest.Scenario){
		func(s *schedtest.Scenario) {
			s.Go("actor", func(*schedtest.Actor) {})
			s.Transition(savedTask, func(a, b trace.Task) bool { return a != b })
		},
		func(s *schedtest.Scenario) {
			s.Go("actor", func(*schedtest.Actor) {})
			s.Transition(
				func() taskSnapshot[alias] { return taskSnapshot[alias]{} },
				func(a, b taskSnapshot[alias]) bool { return a == b },
			)
		},
		func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				m := map[trace.Task]int{savedTask(): 1}
				a.Step("collect")
				if m[savedTask()] != 0 {
					panic("reused task")
				}
			})
		},
		func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) { _ = make(map[taskSnapshot[alias]]int) })
		},
	} {
		_, err := schedtest.Compile(setup)
		want := "Transition"
		if i >= 2 {
			want = "map keys"
		}
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "task_layout_test.go:") {
			t.Errorf("case %d: want %s diagnostic, got %v", i, want, err)
		}
	}
}
