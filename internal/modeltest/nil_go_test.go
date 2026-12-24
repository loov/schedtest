package modeltest

import (
	"context"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func launchNil[T any](f func(T), x T) { go f(x) }

// Go invokes functions with arguments or results through a wrapper.
// Calling a nil function then fails in the child, after the launch.
func TestNilGoSignature(t *testing.T) {
	for i := range 6 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			s.Go("", func(a *schedtest.Actor) {
				switch i {
				case 0:
					var f func()
					go f()
				case 1:
					var f context.CancelFunc
					go f()
				case 2:
					var f context.CancelCauseFunc
					go f(nil)
				case 3:
					var f func() int
					go f()
				case 4:
					launchNil(nil, 1)
				case 5:
					var f func(...int)
					go f()
				}
				a.Step("launched")
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		st := m.Resume(m.Initial, schedtest.Choice{Actor: 0})
		want := "go of nil func value"
		if i >= 2 {
			if err := m.Check(st); err != nil {
				t.Errorf("%d: parent failed: %v", i, err)
				continue
			}
			if _, n := m.Offer(st, 1); n != 1 {
				t.Errorf("%d: child missing", i)
				continue
			}
			st = m.Resume(st, schedtest.Choice{Actor: 1})
			want = strings.TrimPrefix(nilText, "runtime ")
		}
		if err := m.Check(st); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%d: want %s, got %v", i, want, err)
		}
	}
}
