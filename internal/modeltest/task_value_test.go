package modeltest

import (
	"context"
	"fmt"
	"runtime/trace"
	"sync/atomic"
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

type taskParent struct {
	context.Context
	lookups int
}

func (p *taskParent) Value(key any) any {
	p.lookups++
	return p.Context.Value(key)
}

func TestTraceTaskContext(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("task", func(a *schedtest.Actor) {
			type key struct{}
			base, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, 42))
			defer cancel()
			custom := &taskParent{Context: base}
			var current atomic.Value
			current.Store(context.WithValue(context.Background(), key{}, 1))
			for _, parent := range []context.Context{base, custom} {
				child, task := trace.NewTask(parent, "child")
				task.End()
				if child == parent {
					a.Fatal("reused parent")
				}
				a.Step("keep child")
				if _, ok := child.(fmt.Stringer); !ok {
					a.Fatal("missing Stringer")
				}
				current.Store(child)
				if child.Value(key{}) != 42 || child.Done() != base.Done() {
					a.Fatal("lost parent")
				}
				_, nested := trace.NewTask(child, "nested")
				nested.End()
			}
			if custom.lookups != 2 {
				a.Fatal("wrong number of lookups")
			}
		})
	})
}
