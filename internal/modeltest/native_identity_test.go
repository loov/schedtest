package modeltest

import (
	"errors"
	"fmt"
	"testing"

	"github.com/loov/schedtest"
)

type panicMatcher int

func (panicMatcher) Error() string { return "failure" }
func (panicMatcher) Is(error) bool { panic("cannot match") }

func TestNativeBrokenMatcher(t *testing.T) {
	for i := range 3 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			s.Go("actor", func(*schedtest.Actor) {
				var e error = panicMatcher(1)
				switch i {
				case 1:
					e = fmt.Errorf("%w", e)
				case 2:
					e = errors.Join(fmt.Errorf("%w", e))
				}
				defer func() { panic(e) }()
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		if r, err := m.ReplayNative(t, f); err != nil || !r.Reproduced {
			t.Errorf("case %d: %+v, %v", i, r, err)
		}
	}
}

func sharedCause(nested bool) error {
	e := errors.New("fresh")
	if nested {
		return errors.Join(e, fmt.Errorf("%w", e))
	}
	return errors.Join(e, e)
}

func separateCauses(nested bool) error {
	a, b := errors.New("fresh"), errors.New("fresh")
	if nested {
		b = fmt.Errorf("%w", b)
	}
	return errors.Join(a, b)
}

func TestNativeJoinedIdentity(t *testing.T) {
	for i := range 8 {
		cfg := schedtest.ModelConfig{}
		switch i % 4 {
		case 0:
			cfg.Replace = map[string]string{"modeltest.sharedCause": "separateCauses"}
		case 1:
			cfg.Replace = map[string]string{"modeltest.separateCauses": "sharedCause"}
		}
		m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
			s.Go("actor", func(*schedtest.Actor) {
				if i%2 == 0 {
					panic(sharedCause(i >= 4))
				}
				panic(separateCauses(i >= 4))
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		if r, err := m.ReplayNative(t, f); err != nil || r.Reproduced != (cfg.Replace == nil) {
			t.Errorf("case %d: reproduced %t, %v", i, r.Reproduced, err)
		}
	}
}
