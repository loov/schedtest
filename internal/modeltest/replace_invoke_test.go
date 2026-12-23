package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func readReplacement(environmentReader) int { return 3 }

func TestReplaceInvoke(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var r interface{ Read() int } = environmentReader{}
		s.Go("", func(*schedtest.Actor) {
			if r.Read() != 3 {
				panic("wrong reader")
			}
		})
	}
	const key = "modeltest.environmentReader.Read"
	cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, Replace: map[string]string{key: schedtest.Replacement(readReplacement)}}
	cfg.Check(t, setup, schedtest.Options{})
	cfg.Replace[key] = "readMissing"
	if _, err := cfg.Compile(setup); err == nil || !strings.Contains(err.Error(), "must have signature") {
		t.Fatalf("got %v", err)
	}
}
