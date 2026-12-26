package modeltest

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/loov/schedtest"
)

func readReplacement(environmentReader) int { return 3 }

func TestReplaceInvoke(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var r interface{ Read() int } = environmentReader{}
		s.Go("", func(*schedtest.Actor) {
			if r.Read() != 3 {
				panic("wrong reader")
			}
		})
	}
	const key = "modeltest.environmentReader.Read"
	cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, Replace: map[string]string{key: schedtest.Replacement(readReplacement)}}
	cfg.Check(t, setup, schedtest.Options{})
	cfg.Replace[key] = "readMissing"
	if _, err := cfg.Compile(setup); err == nil || !strings.Contains(err.Error(), "must have signature") {
		t.Fatalf("got %v", err)
	}
}

func secondReadReplacement(environmentReader) int { return 4 }

func TestReplaceInvokeOnce(t *testing.T) {
	cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, Replace: map[string]string{
		"modeltest.environmentReader.Read": schedtest.Replacement(readReplacement),
		"modeltest.readReplacement":        schedtest.Replacement(secondReadReplacement),
	}}
	cfg.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			x := environmentReader{}
			var r interface{ Read() int } = x
			read := r.Read
			if x.Read() != 3 || readReplacement(x) != 4 || r.Read() != 3 || read() != 3 {
				panic("applied replacement twice")
			}
		})
	}, schedtest.Options{})
}

func errnoReplacement(syscall.Errno) string { return "other" }

func TestReplaceErrno(t *testing.T) {
	cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, Replace: map[string]string{
		"syscall.Errno.Error": schedtest.Replacement(errnoReplacement),
	}}
	cfg.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			var e error = syscall.EINVAL
			text := e.Error
			code := syscall.EINVAL
			var pointer error = &code
			if syscall.EINVAL.Error() != "other" || e.Error() != "other" || text() != "other" || pointer.Error() != "other" {
				panic("ignored Error replacement")
			}
		})
	}, schedtest.Options{})
}

func errnoIsReplacement(_ syscall.Errno, target error) bool {
	return target == os.ErrNotExist
}

func TestReplaceErrnoIs(t *testing.T) {
	cfg := schedtest.ModelConfig{
		Mode:      schedtest.ModelCompare,
		Replace:   map[string]string{"syscall.Errno.Is": schedtest.Replacement(errnoIsReplacement)},
		Sentinels: []string{"os.ErrPermission", "os.ErrNotExist"},
	}
	cfg.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			code := syscall.EACCES
			var method interface{ Is(error) bool } = code
			if !code.Is(os.ErrNotExist) || !method.Is(os.ErrNotExist) || !errors.Is(code, code) {
				panic("direct match")
			}
			for _, e := range []error{code, &code, &wrapError{code}, errors.Join(code)} {
				if !errors.Is(e, os.ErrNotExist) || errors.Is(e, os.ErrPermission) {
					panic("ignored Is replacement")
				}
			}
		})
	}, schedtest.Options{})
}

func TestConflictingMethodDirectives(t *testing.T) {
	const key = "modeltest.environmentReader.Read"
	for _, setup := range []func(*schedtest.Scenario){
		func(s *schedtest.Scenario) {
			var r interface{ Read() int } = environmentReader{}
			s.Go("read", func(*schedtest.Actor) { _ = r.Read() })
		},
		func(s *schedtest.Scenario) {
			s.Go("read", func(*schedtest.Actor) { _ = environmentReader{}.Read() })
		},
	} {
		for _, cfg := range []schedtest.ModelConfig{{Reject: []string{key}}, {Yield: []string{key}}} {
			cfg.Replace = map[string]string{key: schedtest.Replacement(readReplacement)}
			if _, err := cfg.Compile(setup); err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("conflicting directives for %s: %v", key, err)
			}
		}
	}
}

func originalHook() int { return 1 }
func replacedHook() int { return 2 }

var declaredHook = originalHook
var registeredHook func() int

func registerHook(f func() int) { registeredHook = f }
func init()                     { registerHook(originalHook) }

func TestReplaceGlobalFunction(t *testing.T) {
	const key = "modeltest.originalHook"
	for name, setup := range map[string]func(*schedtest.Scenario){
		"declaration": func(s *schedtest.Scenario) {
			s.Go("declared", func(*schedtest.Actor) {
				if declaredHook() != 2 {
					panic("ignored replacement")
				}
			})
		},
		"setter": func(s *schedtest.Scenario) {
			hook := registeredHook
			s.Go("registered", func(*schedtest.Actor) {
				if hook() != 2 {
					panic("ignored replacement")
				}
			})
		},
		"both": func(s *schedtest.Scenario) {
			s.Go("both", func(*schedtest.Actor) {
				if declaredHook() != 2 || originalHook() != 2 || registeredHook() != 2 {
					panic("inconsistent replacement")
				}
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, Replace: map[string]string{key: schedtest.Replacement(replacedHook)}}
			cfg.Check(t, setup, schedtest.Options{})
			cfg.Replace[key] = schedtest.Replacement(readReplacement)
			if _, err := cfg.Compile(setup); err == nil || !strings.Contains(err.Error(), "must have signature") {
				t.Errorf("want signature error, got %v", err)
			}
		})
	}
}
