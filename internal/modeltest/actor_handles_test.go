package modeltest

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func TestScenarioHandle(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		if s == nil {
			panic("nil scenario")
		}
		s.Go("", func(*schedtest.Actor) {
			if s == nil {
				panic("lost scenario")
			}
		})
	}, schedtest.Options{})
}

func TestSetupChildIndex(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			if a.Index() != 0 {
				panic("first")
			}
		})
		go func() {}()
		s.Go("", func(a *schedtest.Actor) {
			if a.Index() != 1 {
				panic("second")
			}
		})
	}, schedtest.Options{})
}

func mustPanicActor(fn func()) {
	defer func() {
		if recover() == nil {
			panic("nil actor did not panic")
		}
	}()
	fn()
}

func TestNilActor(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		s.Go("", func(*schedtest.Actor) {
			var a *schedtest.Actor
			mustPanicActor(func() { _ = a.Index() })
			mustPanicActor(func() { a.Step("step") })
			mustPanicActor(func() { _ = a.Choose("choose", 2) })
			mustPanicActor(func() { _ = a.ChooseNamed("named", []string{"left", "right"}) })
		})
	}, schedtest.Options{})
}

func TestSetupChildLimit(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"go": func(s *schedtest.Scenario) {
			go func() {}()
			go func() {}()
		},
		"WaitGroup": func(s *schedtest.Scenario) {
			var wg sync.WaitGroup
			wg.Go(func() {})
			wg.Go(func() {})
		},
		"AfterFunc": func(s *schedtest.Scenario) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			context.AfterFunc(ctx, func() {})
			go func() {}()
		},
		"overlap": func(s *schedtest.Scenario) {
			go func() {}()
			s.Go("", func(*schedtest.Actor) { go func() {}() })
		},
	} {
		t.Run(name, func(t *testing.T) {
			for n := 1; n <= 2; n++ {
				m, err := (schedtest.ModelConfig{Goroutines: n}).Compile(setup)
				if err == nil {
					_, err = m.Explore(schedtest.Options{})
				}
				if n == 1 {
					if !errors.As(err, new(schedtest.Limitation)) || !strings.Contains(err.Error(), "concurrent goroutines") {
						t.Errorf("want goroutine limit, got %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestSetupChildReturnsSlot(t *testing.T) {
	m, err := (schedtest.ModelConfig{Goroutines: 1}).Compile(func(s *schedtest.Scenario) {
		done := make(chan struct{})
		go close(done)
		s.Go("", func(*schedtest.Actor) {
			<-done
			go func() {}()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Explore(schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
}
