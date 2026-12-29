package schedtest

import (
	"strings"
	"testing"
)

func TestMissingCompiledGraph(t *testing.T) {
	setup := func(*Scenario) {}
	if _, err := (ModelConfig{}).prepareMachine(setup, nil, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "Run") {
		t.Fatalf("missing compiled graph: %v", err)
	}
}
