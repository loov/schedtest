package modeltest

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// deliver sends the argument captured when the parent launched the goroutine.
func deliver(ch chan int, x int) { ch <- x }

// TestGo checks argument capture and channel operations in child goroutines.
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

// finishTwice replaces WaitGroup.Done.
func finishTwice(wg *sync.WaitGroup) { wg.Add(-2) }

// noSleep replaces time.Sleep, which a go statement cannot start.
func noSleep(time.Duration) {}

// TestReplacedOperation checks that a replacement of a modeled function runs
// wherever the program calls the function.
func TestReplacedOperation(t *testing.T) {
	cfg := schedtest.ModelConfig{Mode: schedtest.ModelCompare, Replace: map[string]string{"sync.WaitGroup.Done": "finishTwice"}}
	for name, setup := range map[string]func(*schedtest.Scenario){
		"call": func(s *schedtest.Scenario) {
			var wg sync.WaitGroup
			wg.Add(2)
			s.Go("", func(*schedtest.Actor) { wg.Done(); wg.Wait() })
		},
		"defer": func(s *schedtest.Scenario) {
			var wg sync.WaitGroup
			wg.Add(2)
			s.Go("", func(*schedtest.Actor) { func() { defer wg.Done() }(); wg.Wait() })
		},
		"go": func(s *schedtest.Scenario) {
			var wg sync.WaitGroup
			wg.Add(2)
			s.Go("", func(*schedtest.Actor) { go wg.Done(); wg.Wait() })
		},
	} {
		t.Run(name, func(t *testing.T) { cfg.Check(t, setup, schedtest.Options{}) })
	}
	cfg.Replace = map[string]string{"time.Sleep": "noSleep"}
	cfg.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) { go time.Sleep(time.Hour) })
	}, schedtest.Options{})
}

// TestGoLimit checks that blocked children count toward the concurrent
// goroutine limit.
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

// plusOne provides the initial function value for the package variable
// transform.
func plusOne(n int) int { return n + 1 }

var transform = plusOne

// converter allows an interface call to consume the result of a package-level
// function variable.
type converter interface {
	// Convert applies the offset to its input.
	Convert(int) int
}

// offset supplies the receiver value for the conversion.
type offset int

// Convert adds the receiver's offset to the transformed argument.
func (x offset) Convert(n int) int { return int(x) + n }

// TestFunctionGlobal combines a call through an initialized function variable
// with interface dispatch.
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
