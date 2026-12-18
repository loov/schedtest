package strings

import (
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
