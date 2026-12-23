package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestSetupSelect(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		ch := make(chan int)
		close(ch)
		select {
		case <-ch:
		case <-ch:
			panic("also ready")
		}
		s.Go("", func(*schedtest.Actor) {})
	})
	if err == nil || !strings.Contains(err.Error(), "multiple ready cases") {
		t.Fatalf("got %v", err)
	}
	schedtest.Check(t, func(s *schedtest.Scenario) {
		ch := make(chan int, 1)
		select {
		case ch <- 1:
		case <-ch:
			panic("not ready")
		default:
			panic("default")
		}
		s.Go("", func(*schedtest.Actor) {
			if <-ch != 1 {
				panic("lost send")
			}
		})
	}, schedtest.Options{})
}
