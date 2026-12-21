package modeltest

import (
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// recoverer has a method that recovers, which programs reach through the
// wrappers of method values, method expressions and embedding.
type recoverer struct{ got any }

func (r *recoverer) stop() { r.got = recover() }

type embedsRecoverer struct{ *recoverer }

type stopper interface{ stop() }

// TestGoBehavior runs small programs on the native runner and in the
// interpreter and requires the same outcome from both. A program checks
// Go's behavior itself and calls Fatal when it sees anything else, so
// the native run also shows that the check describes Go. A program with
// want must fail with that text on both runners.
func TestGoBehavior(t *testing.T) {
	for _, tc := range []struct {
		name  string
		want  string
		setup func(*schedtest.Scenario)
	}{
		{name: "defer close of closed channel", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() {
					ch := make(chan int)
					defer close(ch)
					close(ch)
				}) {
					a.Fatal("close did not panic")
				}
			})
		}},
		{name: "defer close of nil channel", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() { var ch chan int; defer close(ch) }) {
					a.Fatal("close did not panic")
				}
			})
		}},
		{name: "defer Unlock of nil mutex", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() { var mu *sync.Mutex; defer mu.Unlock() }) {
					a.Fatal("Unlock did not panic")
				}
			})
		}},
		{name: "defer Unlock of nil RWMutex", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() { var mu *sync.RWMutex; defer mu.Unlock() }) {
					a.Fatal("Unlock did not panic")
				}
			})
		}},
		{name: "defer Done of nil WaitGroup", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() { var wg *sync.WaitGroup; defer wg.Done() }) {
					a.Fatal("Done did not panic")
				}
			})
		}},
		{name: "defer atomic through nil pointer", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				if !safely(func() { var n *atomic.Int32; defer n.Add(1) }) {
					a.Fatal("Add did not panic")
				}
			})
		}},
		{name: "defer panics once and runs the rest", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				n := 0
				if !safely(func() {
					defer func() { n++ }()
					ch := make(chan int)
					defer close(ch)
					defer func() { n++ }()
					close(ch)
				}) || n != 2 {
					a.Fatalf("ran %d other deferred calls", n)
				}
			})
		}},
		{name: "unrecovered defer close", want: "close of closed channel", setup: func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				ch := make(chan int)
				defer close(ch)
				safely(func() {})
				close(ch)
			})
		}},
		{name: "recovered panic during Goexit", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				func() {
					defer func() { recover() }()
					defer func() { panic(1) }()
					runtime.Goexit()
				}()
				a.Fatal("the recovery canceled Goexit")
			})
		}},
		{name: "recovered panic during Goexit in a caller", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				func() {
					defer func() { recover() }()
					func() {
						defer func() { panic(1) }()
						runtime.Goexit()
					}()
				}()
				a.Fatal("the recovery canceled Goexit")
			})
		}},
		{name: "recover inside a call deferred by Goexit", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				func() {
					defer func() {
						if !safely(func() { panic(1) }) {
							a.Fatal("recover missed the panic")
						}
					}()
					runtime.Goexit()
				}()
				a.Fatal("the recovery canceled Goexit")
			})
		}},
		{name: "unrecovered panic during Goexit", want: "late", setup: func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				defer func() { panic("late") }()
				runtime.Goexit()
			})
		}},
		{name: "recover in a method value", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				r := &recoverer{}
				func() {
					f := r.stop
					defer f()
					panic("x")
				}()
				if r.got != "x" {
					a.Fatal("missed the panic")
				}
			})
		}},
		{name: "recover in a method expression", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				r := &recoverer{}
				func() {
					f := (*recoverer).stop
					defer f(r)
					panic("x")
				}()
				if r.got != "x" {
					a.Fatal("missed the panic")
				}
			})
		}},
		{name: "recover in a promoted method", setup: func(s *schedtest.Scenario) {
			s.Go("", func(a *schedtest.Actor) {
				r := &recoverer{}
				var s stopper = embedsRecoverer{r}
				func() {
					defer s.stop()
					panic("x")
				}()
				if r.got != "x" {
					a.Fatal("missed the panic")
				}
			})
		}},
		{name: "recover in a method value below the deferred call", want: "x", setup: func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				r := &recoverer{}
				defer func() {
					f := r.stop
					f()
				}()
				panic("x")
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(runner string, err error) {
				t.Helper()
				if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
					t.Errorf("%s: want %q, got %v", runner, tc.want, err)
				}
			}
			_, err := schedtest.Explore(t, tc.setup, schedtest.Options{})
			check("native", err)
			m, err := schedtest.Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				// Merging states would hide a program that never ends.
				_, err := m.Explore(schedtest.Options{Exhaustive: true})
				done <- err
			}()
			select {
			case err := <-done:
				check("interpreted", err)
			case <-time.After(time.Minute):
				t.Fatal("the interpreter hangs")
			}
		})
	}
}
