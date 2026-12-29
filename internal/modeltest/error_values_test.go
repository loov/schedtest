package modeltest

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/loov/schedtest"
)

func TestFSSentinelAliases(t *testing.T) {
	cfg := fsSentinels()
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
			if _, ok := errors.AsType[*plainError](err); ok {
				panic("AsType match")
			}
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

func TestJoinStopsAtMatch(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("match", func(*schedtest.Actor) {
			j := errors.Join(errors.New("placeholder"))
			j.(interface{ Unwrap() []error }).Unwrap()[0] = j
			var root interface{ Unwrap() []error }
			if !errors.Is(j, j) || errors.Is(j, nil) || !errors.As(j, &root) || any(root) != j {
				panic("missed root")
			}
			first := &plainError{2}
			for _, err := range []error{errors.Join(first, j), errors.Join(&wrappedError{first}, j)} {
				var found *plainError
				if !errors.Is(err, first) || !errors.As(err, &found) || found != first {
					panic("missed first child")
				}
			}
		})
	})
}

func fsSentinels() schedtest.ModelConfig {
	return schedtest.ModelConfig{Sentinels: []string{"os.ErrNotExist", "io/fs.ErrNotExist",
		"os.ErrExist", "io/fs.ErrExist",
		"os.ErrClosed", "io/fs.ErrClosed",
		"os.ErrPermission", "io/fs.ErrPermission",
		"os.ErrInvalid", "io/fs.ErrInvalid"}}
}
