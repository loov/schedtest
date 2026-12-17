package schedtest

import (
	"context"
	"errors"
	"runtime/trace"
	"slices"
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
