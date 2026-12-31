package dynamic

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

type change interface{ apply(int) int }
type delta[T ~int] struct{ n T }

func (d delta[T]) apply(i int) int { return i + int(d.n) }

type twice struct{}

func (twice) apply(i int) int { return i * 2 }

func nested(a *schedtest.Actor, depth int) (x, y int) {
	defer func() { y++ }()
	if depth == 0 {
		a.Step("leaf")
		return 2, 1
	}
	return nested(a, depth-1)
}

func exercise(s *schedtest.Scenario) {
	data := []int{1, 2, 3}
	tail := data[1:]
	m := map[int]*int{1: &data[1]}
	s.Go("actor", func(a *schedtest.Actor) {
		n := a.Choose("receiver", 2)
		var f change = delta[int]{3}
		if n != 0 {
			f = twice{}
		}
		x, y := nested(a, 2)
		if x != 2 || y != 4 {
			panic("bad frame")
		}
		*m[1] = f.apply(x)
		a.Step("aliased")
		if tail[0] != 5-n || data[1] != tail[0] {
			panic("lost alias")
		}
		delete(m, 1)
		i, j := 1, 2
		for range 5 {
			i, j = j, i
		}
		if i != 2 || j != 1 {
			panic("phi")
		}
		defer func() {
			if recover() == nil {
				panic("missing panic")
			}
		}()
		_ = data[y]
	})
}

func race(s *schedtest.Scenario) {
	var x int
	s.Group("writer", 2, func(a *schedtest.Actor) {
		n := x
		a.Step("publish")
		x = n + 1
	})
	s.Invariant(func() bool { return x < 2 })
}

func timer(s *schedtest.Scenario) {
	ch := make(chan int, 1)
	s.Go("write", func(a *schedtest.Actor) { ch <- 1 })
	s.Go("wait", func(a *schedtest.Actor) {
		select {
		case n := <-ch:
			if n != 1 {
				panic("bad data")
			}
		case <-time.After(time.Second):
		}
	})
}

// Keep both scheduling modes and every instruction limit consistent
// with the traces recorded at b884ccc1.
func TestDynamic(t *testing.T) {
	got := observations(t)
	for _, shared := range []bool{false, true} {
		for _, setup := range []func(*schedtest.Scenario){exercise, race, timer} {
			m, err := (schedtest.ModelConfig{SharedMemory: shared}).Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			stats, err := m.Explore(schedtest.Options{Trace: func(p []schedtest.Choice) { fmt.Fprintln(got, "trace", p) }})
			var f *schedtest.Failure
			if errors.As(err, &f) {
				var v schedtest.Violation
				if !errors.As(err, &v) {
					t.Fatal(err)
				}
				_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(f.Reproducer())})
				if !errors.As(err, &v) {
					t.Fatal("failed replay", err)
				}
				fmt.Fprintln(got, "failure", v, f.Reproducer())
			} else if err != nil || !stats.Complete {
				t.Fatal(err)
			}
			fmt.Fprintln(got, "search", stats.States, stats.Runs, stats.Steps)
		}
	}
	for limit := 1; limit <= 110; limit++ {
		m, err := (schedtest.ModelConfig{MaxInstructions: limit}).Compile(exercise)
		if err == nil {
			_, err = m.Explore(schedtest.Options{})
		}
		var f *schedtest.Failure
		if errors.As(err, &f) {
			err = f.Cause
		}
		var limitErr schedtest.Limitation
		if errors.As(err, &limitErr) {
			fmt.Fprintf(got, "budget %d schedtest.Limitation %v\n", limit, limitErr)
			continue
		}
		fmt.Fprintf(got, "budget %d %T %v\n", limit, err, err)
	}
}
