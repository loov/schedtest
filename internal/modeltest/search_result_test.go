package modeltest

import (
	"errors"
	"fmt"

	"github.com/loov/schedtest"
)

type explorable interface {
	Explore(schedtest.Options) (schedtest.Stats, error)
}

// checkSearch accepts a complete pass or a matching failure that replays
// without reductions. Pass err as want to validate the reference search.
func checkSearch(m explorable, stats schedtest.Stats, err, want error) error {
	if err == nil {
		if !stats.Complete {
			return fmt.Errorf("incomplete search: %+v", stats)
		}
		if want != nil {
			return fmt.Errorf("passed, want %v", want)
		}
		return nil
	}
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || !f.Matches(want) {
		return fmt.Errorf("got %v, want a matching result for %v", err, want)
	}
	path := f.Reproducer()
	if path == nil {
		return fmt.Errorf("missing failure schedule: %v", err)
	}
	_, replay := m.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)})
	if !f.Matches(replay) {
		return fmt.Errorf("failure %v replayed as %v", err, replay)
	}
	return nil
}
