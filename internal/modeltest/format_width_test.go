package modeltest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestModelFormatWidth(t *testing.T) {
	for _, setup := range []func(*schedtest.Scenario){
		func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				args := make([]any, 68)
				for i := range args {
					args[i] = "x"
				}
				a.Step(fmt.Sprintf(strings.Repeat("%1000000s", 68), args...))
			})
		},
		func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				a.Fatalf(strings.Repeat("%[1]*[2]d", 68), 1000000, 1)
			})
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if err == nil || !strings.Contains(err.Error(), "fmt field width exceeds model allocation limit") {
			t.Fatalf("expected fmt field limit, got %v", err)
		}
	}
}
