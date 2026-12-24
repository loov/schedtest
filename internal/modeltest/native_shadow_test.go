package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

type shadowCode int

func panicPackageCode(i int) {
	switch i {
	case 0:
		panic(shadowCode(1))
	case 1:
		panic([1]shadowCode{1})
	default:
		panic(panicNumber[shadowCode](1))
	}
}

func panicLocalCode(i int) {
	type shadowCode int
	type alias = shadowCode
	switch i {
	case 0:
		panic(shadowCode(1))
	case 1:
		panic([1]alias{1})
	default:
		panic(panicNumber[alias](1))
	}
}

func TestNativeShadowedPanic(t *testing.T) {
	for i := range 6 {
		cfg := schedtest.ModelConfig{Replace: map[string]string{"modeltest.panicLocalCode": "panicPackageCode"}}
		if i >= 3 {
			cfg.Replace = map[string]string{"modeltest.panicPackageCode": "panicLocalCode"}
		}
		m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
			s.Go("actor", func(*schedtest.Actor) {
				if i < 3 {
					panicLocalCode(i)
				}
				panicPackageCode(i - 3)
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		if r, err := m.ReplayNative(t, f); err == nil || r.Reproduced || !strings.Contains(err.Error(), "cannot compare panic payload") {
			t.Errorf("case %d: %+v, %v", i, r, err)
		}
	}
}

type aliasCode int

func TestNativeAliasPanic(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("actor", func(*schedtest.Actor) {
			type original = aliasCode
			type aliasCode = original
			panic(aliasCode(1))
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, f := m.Explore(schedtest.Options{})
	if r, err := m.ReplayNative(t, f); err != nil || !r.Reproduced {
		t.Fatalf("%+v, %v", r, err)
	}
}
