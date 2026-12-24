package libmodel

import (
	"context"
	"runtime/trace"
)

type taskKey struct{}

// newTask allocates an identity and reports whether parent is a
// scenario context, which the built-in WithValue cannot wrap.
func newTask(parent context.Context) (*trace.Task, bool) { return nil, false }

func NewTask(parent context.Context, _ string) (context.Context, *trace.Task) {
	if previous, ok := parent.Value(taskKey{}).(*trace.Task); ok {
		_ = *previous
	}
	task, custom := newTask(parent)
	if custom {
		return &taskContext{parent, task}, task
	}
	return context.WithValue(parent, taskKey{}, task), task
}

type taskContext struct {
	context.Context
	task *trace.Task
}

func (c *taskContext) Value(key any) any {
	if _, ok := key.(taskKey); ok {
		return c.task
	}
	return c.Context.Value(key)
}
