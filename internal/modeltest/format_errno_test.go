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
