package schedtest

import (
	"context"
	"errors"
	"runtime/trace"
	"slices"
	"syscall"
	"testing"
	"unsafe"
)

type markerError struct{ n int }

func (*markerError) Error() string { return "marker" }

func TestByteViews(t *testing.T) {
	Check(t, func(s *Scenario) {
		s.Go("views", func(a *Actor) {
			text := "aé"
			b := []byte(text)
			copied := string(b)
			b[0] = 'x'
			view := unsafe.Slice(unsafe.SliceData(b), len(b))
			a.Step("alias")
			view[0] = 'y'
			if copied != text || b[0] != 'y' {
				panic("bytes")
			}
			raw := unsafe.Slice(unsafe.StringData(text), len(text))
			if string(raw) != text {
				panic("string data")
			}
			buf := slices.Grow(b[:1], 10)
			if len(buf) != 1 || cap(buf) < 11 || buf[:3][1] != b[1] {
				panic("grow")
			}
			if copy(buf, "z") != 1 || string(append(buf, "oo"...)) != "zoo" {
				panic("copy")
			}
		})
	}, Options{})
}
func TestSyscallErrors(t *testing.T) {
	Check(t, func(s *Scenario) {
		s.Go("errno", func(*Actor) {
			var err error = syscall.ECONNRESET
			if !errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) || err.Error() != syscall.ECONNRESET.Error() || err.Error() == "" {
				panic("errno")
			}
		})
	}, Options{})
}

func TestTraceAndErrors(t *testing.T) {
	Check(t, func(s *Scenario) {
		s.Go("trace", func(a *Actor) {
			ctx, task := trace.NewTask(context.Background(), "test")
			defer task.End()
			if trace.IsEnabled() || ctx.Err() != nil {
				panic("trace enabled")
			}
			marker := &markerError{3}
			var got *markerError
			if errors.As(errors.New("other"), &got) || !errors.As(marker, &got) || got != marker {
				panic("as")
			}
		})
	}, Options{})
}

type wrappedContext struct {
	context.Context
	done chan struct{}
}

func (c *wrappedContext) Done() <-chan struct{}   { return c.done }
func (c *wrappedContext) Parent() context.Context { return c.Context }

func TestWrappedContext(t *testing.T) {
	Check(t, func(s *Scenario) {
		ctx, cancel := context.WithCancel(context.Background())
		s.Go("watch", func(a *Actor) {
			var wrapper context.Context = &wrappedContext{ctx, make(chan struct{})}
			a.Step("wrapped")
			parent := wrapper.(interface{ Parent() context.Context }).Parent()
			<-parent.Done()
			if parent.Err() != context.Canceled || wrapper.Done() == parent.Done() {
				panic("lost context")
			}
		})
		s.Go("cancel", func(*Actor) { cancel() })
	}, Options{})
}
