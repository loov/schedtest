package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// TestStrings checks the strings functions the model runs on the host.
func TestStrings(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			line := " key=a,b,c "
			key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
			if !ok || key != "key" || !strings.HasPrefix(value, "a") || !strings.HasSuffix(value, "c") {
				panic("cut")
			}
			if strings.SplitN(value, ",", 0) != nil || strings.SplitN("", "", -1) == nil {
				panic("split nilness")
			}
			parts := strings.Split(value, ",")
			if len(parts) != 3 || parts[1] != "b" || strings.Join(parts, "+") != "a+b+c" {
				panic("split")
			}
			if fields := strings.Fields("  "); fields == nil || len(fields) != 0 || strings.Join(nil, ",") != "" {
				panic("fields")
			}
			if strings.ToUpper(strings.Repeat("ab", 2)) != "ABAB" || strings.Index(line, "=") != 4 || strings.ReplaceAll("aaa", "a", "b") != "bbb" {
				panic("other")
			}
			if rest, ok := strings.CutPrefix("v1.2", "v"); !ok || rest != "1.2" || strings.Count("cheese", "e") != 3 {
				panic("prefix")
			}
		})
	}, schedtest.Options{})
}
