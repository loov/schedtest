package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// TestChannels checks rendezvous, FIFO delivery and the zero value received
// after draining a closed channel.
func TestChannels(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		ch := make(chan int)
		buf := make(chan int, 2)
		buf <- 3
		buf <- 5
		close(buf)
		s.Go("", func(*schedtest.Actor) { ch <- 7 })
		s.Go("", func(*schedtest.Actor) {
			var nilch chan int
			select {
			case nilch <- 1:
				panic("nil")
			case x := <-ch:
				if x != 7 {
					panic("wrong value")
				}
			}
			if cap(buf) != 2 || len(buf) != 2 || <-buf != 3 || <-buf != 5 {
				panic("fifo")
			}
			if x, ok := <-buf; ok || x != 0 {
				panic("closed")
			}
			select {
			case <-nilch:
				panic("nil")
			default:
			}
		})
	}
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		m.Search(t, schedtest.Options{})
	}
}

// TestSelectVariants checks that each ready case is available as a separate
// scheduling choice.
func TestSelectVariants(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		ch := make(chan int, 1)
		ch <- 1
		s.Go("", func(*schedtest.Actor) {
			select {
			case <-ch:
			case <-ch:
				panic("second receive")
			default:
				panic("default")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	st := m.Resume(m.Initial, schedtest.Choice{})
	if _, n := m.Offer(st, 0); n != 2 {
		t.Fatal(n)
	}
	if m.Check(m.Resume(st, schedtest.Choice{})) != nil || m.Check(m.Resume(st, schedtest.Choice{Variant: 1})) == nil {
		t.Fatal("wrong select case")
	}
}

// TestNonblockingSelect checks that nonblocking operations take the default
// when no peer is waiting.
func TestNonblockingSelect(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		ch := make(chan int)
		s.Go("", func(*schedtest.Actor) {
			select {
			case ch <- 1:
				panic("no waiting receiver")
			default:
			}
		})
		s.Go("", func(*schedtest.Actor) {
			select {
			case <-ch:
				panic("no waiting sender")
			default:
			}
		})
	}, schedtest.Options{})
}

// TestDeferredClose checks that a deferred close follows the final send.
func TestDeferredClose(t *testing.T) {
	schedtest.ModelConfig{}.Check(t, func(s *schedtest.Scenario) {
		ch := make(chan int)
		s.Go("", func(*schedtest.Actor) { defer close(ch); ch <- 42 })
		s.Go("", func(*schedtest.Actor) {
			if x := <-ch; x != 42 {
				panic("lost value")
			}
			if _, ok := <-ch; ok {
				panic("still open")
			}
		})
	}, schedtest.Options{})
}

// Neither select can queue on ch because it already has a ready case.
func TestSelectCannotPark(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		ch, done := make(chan int), make(chan int)
		close(done)
		s.Go("send", func(*schedtest.Actor) {
			select {
			case ch <- 1:
				panic("impossible send")
			case <-done:
			}
		})
		s.Go("recv", func(*schedtest.Actor) {
			select {
			case <-ch:
				panic("impossible receive")
			case <-done:
			}
		})
	}
	outcomes(t, setup, true)
}

func TestBufferedHandoff(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"empty": func(s *schedtest.Scenario) {
			ch := make(chan int, 1)
			s.Go("recv", func(*schedtest.Actor) {
				if x, ok := <-ch; !ok || x != 7 {
					panic("missed send")
				}
			})
			s.Go("send", func(a *schedtest.Actor) {
				ch <- 7
				if len(ch) == 0 {
					a.Step("out/direct")
				} else {
					a.Step("out/queued")
				}
			})
		},
		"full": func(s *schedtest.Scenario) {
			ch := make(chan int, 2)
			ch <- 1
			ch <- 2
			s.Go("send", func(*schedtest.Actor) {
				select {
				case ch <- 3:
				case <-chan int(nil):
				}
			})
			s.Go("recv", func(a *schedtest.Actor) {
				select {
				case x, ok := <-ch:
					if !ok || x != 1 {
						panic("head")
					}
				default:
					panic("ready")
				}
				if len(ch) == 2 {
					a.Step("out/direct")
				} else {
					a.Step("out/queued")
				}
				if <-ch != 2 || <-ch != 3 {
					panic("fifo")
				}
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := outcomes(t, setup, true)
			if !got["direct "] || !got["queued "] {
				t.Errorf("got %v", got)
			}
			schedtest.Check(t, setup, schedtest.Options{Verify: true})
		})
	}
}

func contractChannel[T any](c chan T, op int) bool {
	switch op {
	case 0:
		_, ok := <-c
		return !ok
	case 1:
		private := make(chan int, 1)
		private <- 1
	default:
		select {
		case <-c:
		default:
			return false
		}
	}
	return true
}

//schedtest:requires contractChannel(c, op)
func requireChannel(c chan int, op int) {}

// Ready operations can run in setup itself, but a contract must
// reject even a closed-channel read or a write to its own buffer.
func TestContractChannel(t *testing.T) {
	type input struct {
		Op    int
		Setup bool
	}
	for _, setup := range []bool{false, true} {
		for op := range 3 {
			m, err := schedtest.CompileCase(input{op, setup}, func(s *schedtest.Scenario, in input) {
				c := make(chan int)
				close(c)
				if !contractChannel(c, in.Op) {
					panic("setup")
				}
				if in.Setup {
					requireChannel(c, in.Op)
				}
				s.Go("check", func(*schedtest.Actor) {
					if !in.Setup {
						requireChannel(c, in.Op)
					}
				})
			})
			if err == nil {
				_, err = m.Explore(schedtest.Options{})
			}
			if err == nil || !strings.Contains(err.Error(), "scheduling point in contract: channel") {
				t.Errorf("setup %v op %d: %v", setup, op, err)
			}
		}
	}
}
