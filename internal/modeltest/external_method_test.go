package modeltest

import (
	"bytes"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestExternalMethodPosition(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var r interface{ Len() int } = new(bytes.Buffer)
		s.Go("", func(*schedtest.Actor) { r.Len() })
	})
	if err == nil || !strings.Contains(err.Error(), "external_method_test.go:") || !strings.Contains(err.Error(), "bytes.Buffer") {
		t.Fatalf("got %v", err)
	}
}
