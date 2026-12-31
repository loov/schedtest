package modeltest

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/snapshotprogram"
	"github.com/loov/schedtest/native"
)

func TestScenarioHandle(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		if s == nil || s.Scheduler == nil {
			panic("nil scenario")
		}
		s.Go("", func(*schedtest.Actor) {
			if s == nil || s.Scheduler == nil {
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

// TestScenarioRun rejects attempts to install native callbacks into
// the model's opaque Scheduler.
func TestScenarioRun(t *testing.T) {
	type view native.Scheduler
	for _, setup := range []func(*schedtest.Scenario){
		func(s *schedtest.Scenario) {
			s.Check = func() error { return nil }
			s.Go("", func(*schedtest.Actor) {})
		},
		func(s *schedtest.Scenario) {
			n := 99
			(*view)(s.Scheduler).Before = nil
			s.Go("", func(*schedtest.Actor) {
				if n != 99 {
					panic("overwrote captured variable")
				}
			})
		},
	} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), "actor_handles_test.go:") || !strings.Contains(err.Error(), "Scheduler") {
			t.Errorf("want a Scheduler access error, got %v", err)
		}
	}
	type alias = native.Scheduler
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var r *alias = s.Scheduler
		s.Go("", func(*schedtest.Actor) {
			if r != s.Scheduler {
				panic("lost Scheduler identity")
			}
		})
	}, schedtest.Options{})
}

func TestRegistrationHandle(t *testing.T) {
	for _, setup := range []func(*schedtest.Scenario){
		func(s *schedtest.Scenario) {
			var other *schedtest.Scenario
			other.Go("other", func(*schedtest.Actor) {})
		},
		func(s *schedtest.Scenario) {
			other := &schedtest.Scenario{}
			other.Group("other", 2, func(*schedtest.Actor) {})
		},
		func(s *schedtest.Scenario) {
			s.Go("actor", func(*schedtest.Actor) {})
			other := &schedtest.Scenario{Scheduler: new(native.Scheduler)}
			other.Invariant(func() bool { return true })
		},
		func(s *schedtest.Scenario) {
			s.Go("actor", func(*schedtest.Actor) {})
			(*schedtest.Scenario)(nil).Transition(func() int { return 0 }, func(int, int) bool { return true })
		},
	} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), "actor_handles_test.go:") {
			t.Errorf("want a registration error, got %v", err)
		}
	}
	schedtest.Check(t, func(s *schedtest.Scenario) {
		alias := *s
		alias.Go("alias", func(*schedtest.Actor) {})
	}, schedtest.Options{})
}

func TestActorHandle(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		type alias = schedtest.Actor
		zero := new(alias)
		s.Group("member", 2, func(a *schedtest.Actor) {
			b := new(alias)
			a.Step("start")
			if a == zero || a == b || b.Index() != 0 || zero.Index() != 0 {
				panic("actor aliases a heap object")
			}
		})
	}, schedtest.Options{})
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("actor", func(*schedtest.Actor) { new(schedtest.Actor).Step("unregistered") })
	})
	if err == nil {
		_, err = m.Explore(schedtest.Options{})
	}
	if !errors.As(err, new(schedtest.Limitation)) {
		t.Errorf("want an error for an unregistered actor, got %v", err)
	}
}

// A model overlay keeps this intentional copy of an atomic value out
// of the test binary.
func TestCopiedActor(t *testing.T) {
	cfg := copiedActorConfig()
	if _, err := cfg.Compile(snapshotprogram.Setup); err == nil || !strings.Contains(err.Error(), "copy of Actor") {
		t.Errorf("want a copy error, got %v", err)
	}
}

func namedChoice(a *schedtest.Actor) int {
	return a.ChooseNamed("named", []string{"left", "right"})
}

func TestForeignActor(t *testing.T) {
	for op := range 3 {
		m, err := schedtest.CompileCase(op, func(s *schedtest.Scenario, op int) {
			type alias = schedtest.Actor
			c := make(chan *alias, 1)
			s.Go("owner", func(a *schedtest.Actor) {
				if op == 1 {
					go func() { a.Choose("choose", 2) }()
				}
				c <- a
			})
			s.Go("other", func(*schedtest.Actor) {
				a := <-c
				switch op {
				case 0:
					a.Step("step")
				case 2:
					namedChoice(a)
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if !errors.As(err, new(schedtest.Limitation)) || !strings.Contains(err.Error(), "another actor") {
			t.Errorf("op %d: want a foreign actor error, got %v", op, err)
		}
	}
	schedtest.Check(t, func(s *schedtest.Scenario) {
		go func() {}()
		c := make(chan *schedtest.Actor, 1)
		s.Go("owner", func(a *schedtest.Actor) {
			namedChoice(a)
			c <- a
		})
		s.Go("other", func(a *schedtest.Actor) {
			if (<-c).Index() != 0 {
				panic("wrong index")
			}
			a.Step("step")
		})
	}, schedtest.Options{})
}

func copiedActorConfig() schedtest.ModelConfig {
	src := `package snapshotprogram

import "github.com/loov/schedtest"

func clone[T any](p *T) *T { x := *p; return &x }

func Setup(s *schedtest.Scenario) {
 s.Go("actor", func(a *schedtest.Actor) { _ = clone(a).Index() })
}`
	return schedtest.ModelConfig{Overlay: map[string][]byte{"program.go": []byte(src)}}
}
