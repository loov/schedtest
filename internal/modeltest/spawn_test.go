package modeltest

import (
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func deliver(ch chan int, x int) { ch <- x }

func TestGo(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		cfg := schedtest.ModelConfig{Goroutines: 1, Mode: mode}
		cfg.Check(t, func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				c := make(chan int, 1)
				var wg sync.WaitGroup
				var x int
				for i := range 3 {
					wg.Go(func() { x += i })
					wg.Wait()
				}
				if x != 3 {
					panic("lost completion")
				}
				go deliver(c, x)
				x = 0
				if <-c != 3 {
					panic("late argument")
				}
				go close(c)
				if _, ok := <-c; ok {
					panic("open")
				}
			})
		}, schedtest.Options{})
	}
}

func TestGoLimit(t *testing.T) {
	m, err := (schedtest.ModelConfig{Goroutines: 1}).Compile(func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) { c := make(chan int); go deliver(c, 1); go deliver(c, 2) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "exceeded 1 concurrent") {
		t.Fatal(err)
	}
}

func plusOne(n int) int { return n + 1 }

var transform = plusOne

type converter interface{ Convert(int) int }
type offset int

func (x offset) Convert(n int) int { return int(x) + n }

func TestFunctionGlobal(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var x any = offset(2)
		s.Go("", func(*schedtest.Actor) {
			f, ok := x.(converter)
			if !ok || f.Convert(transform(2)) != 5 {
				panic("dispatch")
			}
		})
	}, schedtest.Options{})
}
