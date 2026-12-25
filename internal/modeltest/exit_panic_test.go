package modeltest

import (
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestExitDuringPanic(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			defer func() { runtime.Goexit() }()
			panic("superseded")
		})
		s.Go("", func(*schedtest.Actor) {
			defer func() { runtime.Goexit() }()
			var p *int
			*p = 1
		})
	}, schedtest.Options{})
}

// A defer can change the outcome even when the program never calls recover.
func TestUnwindWithoutRecover(t *testing.T) {
	for i := range 4 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			s.Go("actor", func(*schedtest.Actor) {
				defer func() {
					if i == 3 {
						<-make(chan int)
					}
					panic("second")
				}()
				switch i {
				case 0:
					panic(nil)
				case 1:
					var a []int
					_ = a[i]
				default:
					panic("first")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if i == 3 {
			if !errors.As(err, new(schedtest.Deadlock)) {
				t.Errorf("blocking defer: %v", err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "panic: second") {
			t.Errorf("case %d: %v", i, err)
		}
	}
}
