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
			if p := strings.SplitN(value, ",", 2); len(p) != 2 || p[1] != "b,c" {
				panic("split remainder")
			}
			if p := strings.SplitN("åäö", "", 2); len(p) != 2 || p[1] != "äö" {
				panic("split runes")
			}
			if p := strings.SplitN("abc", ":", 3); cap(p) != 3 || p[:3][2] != "" {
				panic("split spare capacity")
			}
			if p := strings.SplitN(strings.Repeat("x", 8192), ",", 10000); len(p) != 1 || len(p[0]) != 8192 || cap(p) != 8193 {
				panic("split absent")
			}
			if strings.Replace(value, ",", "", 0) != value || strings.ReplaceAll(value, ",", "") != "abc" {
				panic("replace")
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
