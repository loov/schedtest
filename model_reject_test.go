package schedtest

import (
	"os"
	"strings"
	"testing"
)

func rejectedBranch(s *Scenario) {
	s.Go("environment", func(*Actor) { _ = os.Getenv("HOME") })
}

func TestReject(t *testing.T) {
	cfg := ModelConfig{Reject: []string{"os.Getenv"}}
	m, err := cfg.Compile(rejectedBranch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(Options{}); err == nil || !strings.Contains(err.Error(), "unexpected call to os.Getenv") {
		t.Fatalf("expected rejected call, got %v", err)
	}
	cfg.Reject = []string{"os.Getwd"}
	if _, err := cfg.Compile(rejectedBranch); err == nil || !strings.Contains(err.Error(), "unused rejection") {
		t.Fatalf("expected stale rejection, got %v", err)
	}
}
