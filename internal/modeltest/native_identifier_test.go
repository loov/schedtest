package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/widget.v2"
)

type Identifier int
type OtherIdentifier = Identifier
type identifierAlias = Identifier
type BuiltinAlias = int

func originalIdentifier() { panic(panicNumber[struct{ Identifier }](42)) }
func otherIdentifier()    { panic(panicNumber[struct{ OtherIdentifier }](42)) }

func TestNativeGenericIdentifier(t *testing.T) {
	for i := range 7 {
		cfg := schedtest.ModelConfig{}
		if i == 0 {
			cfg.Replace = map[string]string{"modeltest.originalIdentifier": "otherIdentifier"}
		}
		if i == 1 {
			cfg.Replace = map[string]string{"modeltest.otherIdentifier": "originalIdentifier"}
		}
		m, err := schedtest.CompileCaseWithConfig(cfg, i, func(s *schedtest.Scenario, i int) {
			s.Go("panic", func(*schedtest.Actor) {
				switch i {
				case 0, 2:
					originalIdentifier()
				case 1, 3:
					otherIdentifier()
				case 4:
					panic(panicNumber[struct{ *OtherIdentifier }](42))
				case 5:
					panic(panicNumber[struct{ BuiltinAlias }](42))
				case 6:
					panic(panicNumber[widget.Code](42))
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, failure)
		if err != nil || r.Reproduced != (i >= 2) {
			t.Errorf("case %d: match %t, %v", i, r.Reproduced, err)
		}
	}
}

func TestCaseGenericIdentifier(t *testing.T) {
	type fields = struct {
		identifierAlias
		panicNumber[int]
		x widget.Code
	}
	_, err := schedtest.CompileCase(panicNumber[fields](1), func(s *schedtest.Scenario, n panicNumber[fields]) {
		s.Go("op", func(*schedtest.Actor) {
			if n != 1 {
				panic("bad input")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}
