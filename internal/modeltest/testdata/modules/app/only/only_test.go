// Package only imports dep through mid alone.
package only

import (
	"strings"
	"testing"

	"mid"

	"github.com/loov/schedtest"
)

func Test(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var x mid.Holder
		s.Go("a", func(*schedtest.Actor) { x.T.Mu.Lock(); x.T.N--; x.T.Mu.Unlock() })
	})
	if err == nil {
		_, err = m.Explore(schedtest.Options{})
	}
	if err == nil || !strings.Contains(err.Error(), "dep.go:12: T invariant t.N >= 0") {
		t.Error(err)
	}
}
