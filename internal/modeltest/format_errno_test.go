package modeltest

import (
	"errors"
	"fmt"
	"syscall"
	"testing"

	"github.com/loov/schedtest"
)

func TestFormatReplacedErrno(t *testing.T) {
	cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, Replace: map[string]string{
		"syscall.Errno.Error": schedtest.Replacement(errnoReplacement),
	}}
	cfg.Check(t, func(s *schedtest.Scenario) {
		s.Go("format", func(*schedtest.Actor) {
			var err error = syscall.EINVAL
			if err.Error() != "other" || fmt.Sprintf("%v %q", err, syscall.EINVAL) != "other \"other\"" {
				panic("Sprintf")
			}
			if got := fmt.Sprint(err, 2, syscall.EINVAL); got != "other 2 other" {
				panic(got)
			}
			if got := fmt.Sprintln(err); got != "other\n" {
				panic(got)
			}
			if got := fmt.Errorf("op: %w", err); got.Error() != "op: other" || !errors.Is(got, err) {
				panic("Errorf")
			}
			if got := fmt.Sprintf("%d", err); got != fmt.Sprint(int(syscall.EINVAL)) {
				panic("numeric")
			}
		})
	}, schedtest.Options{})
}

func TestFormatJoinedErrno(t *testing.T) {
	cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, Replace: map[string]string{
		"syscall.Errno.Error": schedtest.Replacement(errnoReplacement),
	}}
	cfg.Check(t, func(s *schedtest.Scenario) {
		s.Go("format", func(*schedtest.Actor) {
			var code error = syscall.EINVAL
			inner := errors.Join(code)
			joined := errors.Join(errors.New("outer"), inner)
			const text = "outer\nother"
			if joined.Error() != text || fmt.Sprintf("%v", joined) != text || fmt.Sprint(joined, 2) != text+" 2" || fmt.Sprintln(joined) != text+"\n" {
				panic("ignored Error replacement")
			}
			if got := fmt.Errorf("op: %w", joined); got.Error() != "op: "+text || !errors.Is(got, code) {
				panic("wrong wrapped join")
			}
			children := inner.(interface{ Unwrap() []error }).Unwrap()
			other := syscall.EPERM
			children[0] = &other
			if joined.Error() != text {
				panic("ignored pointer replacement")
			}
			children[0] = errors.New("changed")
			if fmt.Sprint(joined) != "outer\nchanged" {
				panic("stale child")
			}
		})
	}, schedtest.Options{})
}
