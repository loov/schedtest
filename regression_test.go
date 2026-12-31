package schedtest

import (
	"bytes"
	"strings"
	"testing"
)

// TestScenarioRegression checks that the generated test carries the scenario
// setup and replay options.
func TestScenarioRegression(t *testing.T) {
	f := Failure{Path: []Choice{{Actor: 2}, {Actor: 1}}, Shorter: []Choice{{Actor: 1}}}
	var buf bytes.Buffer
	cfg := ModelConfig{SharedMemory: true, Replace: map[string]string{"pkg.Work": "work"}}
	if err := cfg.WriteScenario(&buf, "demo", "TestFound", "twoWriters", &f); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"Schedule: \"1\"", "SharedMemory: 0 == 0", "\"pkg.Work\": \"work\"", "cfg.Check(t, twoWriters"} {
		if !strings.Contains(buf.String(), part) {
			t.Fatal(buf.String())
		}
	}
}

func TestRegressionBooleans(t *testing.T) {
	f := Failure{Path: []Choice{{Actor: 0}}}
	var buf bytes.Buffer
	cfg := ModelConfig{SharedMemory: true, Replace: map[string]string{"true": "false"}}
	if err := cfg.WriteScenario(&buf, "demo", "TestFound", "setup", &f); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), ": true") || strings.Contains(buf.String(), ": false") || !strings.Contains(buf.String(), `"true": "false"`) {
		t.Fatal(&buf)
	}
}
func TestScenarioRegressionBuiltins(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  ModelConfig
		ok   bool
	}{
		{"string", ModelConfig{Replace: map[string]string{}}, false},
		{"string", ModelConfig{Reject: []string{"test"}}, false},
		{"uint8", ModelConfig{Overlay: map[string][]byte{"a.go": {0}}}, false},
		{"nil", ModelConfig{}, true},
		{"string", ModelConfig{SharedMemory: true}, true},
		{"uint8", ModelConfig{Yield: []string{"yield"}}, true},
	} {
		f := Failure{Path: []Choice{{}}}
		var b bytes.Buffer
		if err := tc.cfg.WriteScenario(&b, "demo", "TestFound", tc.name, &f); (err == nil) != tc.ok {
			t.Errorf("%s, %v\n%s", tc.name, err, b.String())
		}
	}
}
