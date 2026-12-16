package model_test

import (
	"context"
	"testing"
	"time"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/model"
)

type closer interface{ Close() }
type countClose struct{ n int }

func (c *countClose) Close() { c.n++ }

func TestCancellation(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		parent, cancel := context.WithTimeout(context.Background(), time.Second)
		child, stop := context.WithCancel(parent)
		var counter countClose
		var c closer = &counter
		s.Go("", func(*schedtest.Actor) { cancel() })
		s.Go("", func(*schedtest.Actor) {
			defer stop()
			defer c.Close()
			<-child.Done()
			if child.Err() != parent.Err() || (child.Err() != context.Canceled && child.Err() != context.DeadlineExceeded) {
				panic("wrong cancellation")
			}
			if _, ok := child.Deadline(); !ok {
				panic("lost deadline")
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
