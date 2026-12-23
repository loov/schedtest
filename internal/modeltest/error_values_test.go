package modeltest

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/loov/schedtest"
)

func TestFSSentinelAliases(t *testing.T) {
	cfg := schedtest.ModelConfig{Sentinels: []string{"os.ErrNotExist", "io/fs.ErrNotExist",
		"os.ErrExist", "io/fs.ErrExist",
		"os.ErrClosed", "io/fs.ErrClosed",
		"os.ErrPermission", "io/fs.ErrPermission",
		"os.ErrInvalid", "io/fs.ErrInvalid"}}
	m, err := cfg.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			if !errors.Is(os.ErrNotExist, fs.ErrNotExist) ||
				!errors.Is(fs.ErrPermission, os.ErrPermission) ||
				!errors.Is(os.ErrExist, fs.ErrExist) ||
				!errors.Is(os.ErrInvalid, fs.ErrInvalid) ||
				!errors.Is(os.ErrClosed, fs.ErrClosed) ||
				errors.Is(os.ErrExist, fs.ErrNotExist) {
				panic("sentinel alias")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Explore(schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
}
