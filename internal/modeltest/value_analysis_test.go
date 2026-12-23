package modeltest

import (
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

type modeledStamp time.Time
type modeledStampAlias = time.Time

func TestModeledConversion(t *testing.T) {
	for _, setup := range []func(*schedtest.Scenario){
		func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				a := make([]modeledStamp, 1)
				a[0] = modeledStamp(time.Now())
			})
		},
		func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var a modeledStamp
				_ = (*time.Time)(&a)
			})
		},
	} {
		_, err := schedtest.Compile(setup)
		if err == nil || !strings.Contains(err.Error(), "unsupported conversion") || !strings.Contains(err.Error(), "value_analysis_test.go:") {
			t.Fatalf("expected conversion error, got %v", err)
		}
	}
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			now := time.Now()
			if !modeledStampAlias(now).Equal(now) {
				panic("alias")
			}
		})
	}, schedtest.Options{})
}
