package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

//schedtest:ensures p == &n && *p == old(x) && func() bool { return p == &n }() && func() (n bool) { n = true; return }()
func returnAddress[T ~int](x T) (n T, p *T) {
	defer func() { n = x }()
	p = &n
	return
}

//schedtest:ensures p != &n
func wrongAddress() (n int, p *int) { p = &n; return }

func TestResultAddress(t *testing.T) {
	for i := range 2 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			s.Go("", func(*schedtest.Actor) {
				if i == 0 {
					returnAddress(7)
				} else {
					wrongAddress()
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if i == 0 && err != nil || i == 1 && (err == nil || !strings.Contains(err.Error(), "ensures failed")) {
			t.Errorf("%d: %v", i, err)
		}
	}
}
