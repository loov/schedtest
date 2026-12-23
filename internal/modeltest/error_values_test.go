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

func TestJoinUnwrapChildren(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			first, second := errors.New("one"), errors.New("two")
			err := errors.Join(nil, first, second)
			list := err.(interface{ Unwrap() []error })
			children := list.Unwrap()
			if len(children) != 2 || children[0] != first || children[1] != second || errors.Unwrap(err) != nil {
				panic("children")
			}
			a.Step("keep slice")
			children[1] = first
			if list.Unwrap()[1] != first || errors.Is(err, second) || err.Error() != "one\none" {
				panic("child identity")
			}
		})
	}, schedtest.Options{})
}

func TestJoinShared(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			err := errors.New("leaf")
			for range 40 {
				err = errors.Join(err, err)
			}
			var dst *plainError
			if !errors.Is(err, err) || errors.Is(err, errors.New("absent")) || errors.As(err, &dst) {
				panic("match")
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
