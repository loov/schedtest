package io

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

var EOF = errors.New("local")

func TestSentinelCollision(t *testing.T) {
	cfg := schedtest.ModelConfig{Sentinels: []string{"io.EOF"}}
	_, err := cfg.Compile(func(s *schedtest.Scenario) {
		s.Go("compare", func(*schedtest.Actor) { _ = EOF == io.EOF })
	})
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("want ambiguous sentinel: %v", err)
	}
}
