package modeltest

import (
	"bytes"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestExternalMethodPosition(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var r interface{ Len() int } = new(strings.Reader)
		s.Go("", func(*schedtest.Actor) { r.Len() })
	})
	if err == nil || !strings.Contains(err.Error(), "external_method_test.go:") || !strings.Contains(err.Error(), "strings.Reader") {
		t.Fatalf("got %v", err)
	}
}

func TestBufferMethods(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		var b bytes.Buffer
		var r interface{ Len() int } = &b
		s.Go("write", func(*schedtest.Actor) {
			b.Grow(3)
			p := append(b.AvailableBuffer(), "abc"...)
			b.Write(p)
			b.Bytes()[1] = 'x'
			if r.Len() != 3 || b.String() != "axc" {
				panic("buffer contents")
			}
			b.Reset()
			if r.Len() != 0 || b.Cap() < 3 {
				panic("buffer reset")
			}
		})
	}, schedtest.Options{})
}
