package strings

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// TestShadow calls the package's own ToLower, not the intrinsic for the
// standard library function of the same name.
func TestShadow(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		s.Go("lower", func(*schedtest.Actor) {
			if ToLower("ABC") != "custom" {
				panic("called the standard strings.ToLower")
			}
		})
	}, schedtest.Options{})
}

// TestConfigName keeps package.Name keys for the scenario package.
func TestConfigName(t *testing.T) {
	cfg := schedtest.ModelConfig{Yield: []string{"strings.spin"}}
	cfg.Check(t, func(s *schedtest.Scenario) {
		s.Go("spin", func(*schedtest.Actor) { spin() })
	}, schedtest.Options{})
}

func spin() {}

func lower(string) string { return "replacement" }

type Builder struct{}

func (*Builder) Reset() {}

func TestAmbiguousBoundary(t *testing.T) {
	both := func(s *schedtest.Scenario) {
		s.Go("both", func(*schedtest.Actor) {
			_ = ToLower("A")
			_ = strings.ToLower("B")
		})
	}
	methods := func(s *schedtest.Scenario) {
		s.Go("both", func(*schedtest.Actor) {
			var a Builder
			var b strings.Builder
			a.Reset()
			b.Reset()
		})
	}
	const name = "strings.ToLower"
	replace := schedtest.ModelConfig{Replace: map[string]string{name: "lower"}}
	for _, tt := range []struct {
		cfg   schedtest.ModelConfig
		setup func(*schedtest.Scenario)
	}{
		{replace, both},
		{schedtest.ModelConfig{Reject: []string{name}}, both},
		{schedtest.ModelConfig{Yield: []string{"strings.Builder.Reset"}}, methods},
	} {
		if _, err := tt.cfg.Compile(tt.setup); err == nil || !strings.Contains(err.Error(), "ambiguous") {
			t.Errorf("want ambiguous boundary: %v", err)
		}
	}
	replace.Check(t, func(s *schedtest.Scenario) {
		s.Go("local", func(*schedtest.Actor) {
			if ToLower("A") != "replacement" || ToLower("B") != "replacement" {
				panic("missing replacement")
			}
		})
	}, schedtest.Options{})
}
