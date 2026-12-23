package modeltest

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

type doneOnly interface{ Done() <-chan struct{} }

func TestContextNarrow(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var d doneOnly = ctx
			if d.Done() == nil || d.Done() != ctx.Done() {
				panic("done")
			}
			var x interface{ Value(any) any } = context.WithValue(ctx, "key", "value")
			if x.Value("key") != "value" {
				panic("value")
			}
		})
	}, schedtest.Options{})
}

func TestContextStringer(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if _, ok := any(context.Background()).(fmt.Stringer); !ok {
				panic("not a Stringer")
			}
		})
	}, schedtest.Options{})
}

func TestDetachedContextIdentity(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		parent := context.WithValue(context.Background(), "key", "value")
		first := context.WithoutCancel(parent)
		s.Go("", func(a *schedtest.Actor) {
			a.Step("again")
			second := context.WithoutCancel(parent)
			if first != second || any(first) != any(second) || first == context.WithoutCancel(context.Background()) {
				panic("detached identity")
			}
			if context.WithValue(parent, first, 1).Value(second) != 1 {
				panic("key")
			}
		})
	}, schedtest.Options{})
}

func checkContextMismatch(first, second context.Context) {
	var value atomic.Value
	value.Store(first)
	defer func() {
		if recover() == nil {
			panic("stored different context types")
		}
	}()
	value.Store(second)
}

func TestContextDynamicTypes(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			bg := context.Background()
			checkContextMismatch(bg, context.TODO())
			ctx, cancel := context.WithCancel(bg)
			defer cancel()
			timer, stop := context.WithTimeout(bg, time.Hour)
			defer stop()
			checkContextMismatch(ctx, timer)
			checkContextMismatch(ctx, context.WithValue(ctx, "key", 1))
			checkContextMismatch(context.WithoutCancel(bg), bg)
			d, _ := timer.Deadline()
			equal, stopEqual := context.WithDeadline(timer, d)
			defer stopEqual()
			checkContextMismatch(ctx, equal)
			inherited, stopInherited := context.WithTimeout(timer, 2*time.Hour)
			defer stopInherited()
			var value atomic.Value
			value.Store(ctx)
			value.Store(inherited)
		})
	}, schedtest.Options{})
}
