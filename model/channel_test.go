package model_test

import (
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/model"
)

func TestChannels(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		ch := make(chan int)
		buf := make(chan int, 2)
		buf <- 3
		buf <- 5
		close(buf)
		s.Go(func() { ch <- 7 })
		s.Go(func() {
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
	for _, cfg := range []model.Config{{}, {Compare: true}} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		m.Search(t, schedtest.Options{})
	}
}

func TestSelectVariants(t *testing.T) {
	m, err := model.Compile(func(s *schedtest.Scenario) {
		ch := make(chan int, 1)
		ch <- 1
		s.Go(func() {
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
