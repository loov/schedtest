package modeltest

import (
	"context"
	"runtime/trace"
	"testing"

	"github.com/loov/schedtest"
)

func savedTask() trace.Task {
	_, task := trace.NewTask(context.Background(), "saved")
	defer task.End()
	return *task
}

func TestTraceTaskValue(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var tasks [2]trace.Task
		s.Go("tasks", func(a *schedtest.Actor) {
			for i := range tasks {
				tasks[i] = savedTask()
				a.Step("keep id")
				if tasks[i] == (trace.Task{}) {
					panic("zero task")
				}
			}
			if tasks[0] == tasks[1] {
				panic("reused task")
			}
			alias := tasks[0]
			if alias != tasks[0] {
				panic("lost task")
			}
		})
	}
	schedtest.Both(t, setup)
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, setup, schedtest.Options{})
}
