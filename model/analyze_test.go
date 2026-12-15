package model_test

import (
	"encoding/base64"
	"errors"
	"html"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/model"
)

func externalCode() string { return strconv.Itoa(42) }
func fixedCode(n int) string {
	if n != 42 {
		panic("unexpected input")
	}
	return "fixed"
}

var sharedCounter int

func TestPreflight(t *testing.T) {
	_, err := model.Compile(func(s *schedtest.Scenario) {
		s.Go("bad", func(a *schedtest.Actor) {
			if a.Index() > 0 {
				sharedCounter++
				_ = externalCode()
			}
			ch := make(chan int)
			<-ch
		})
	})
	if err == nil {
		t.Fatal("missing errors")
	}
	for _, want := range []string{"analyze_test.go:", "externalCode", "strconv.Itoa", "mutable global", "sharedCounter", "make chan", "<-", "→"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q: %v", want, err)
		}
	}
}

func TestReplacement(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("read", func() {
			if externalCode() != fixedCode(42) {
				panic("unexpected result")
			}
		})
	}
	cfg := model.Config{Compare: true, Replace: map[string]string{"strconv.Itoa": "fixedCode"}}
	m, err := cfg.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := model.Compile(setup); err == nil {
		t.Fatal("state leaked across compilations")
	}
	cfg.Replace["strconv.Itoa"] = "externalCode"
	if _, err := cfg.Compile(setup); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatal(err)
	}
}

func TestAssertions(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go(func(a *schedtest.Actor) {
			if a.Choose("choose", 2) == 1 {
				a.Fatalf("bad value %d %q", 3, "foo")
			}
		})
	}
	_, err := schedtest.Explore(t, setup, schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "bad value 3") {
		t.Fatal(err)
	}
	m, err := model.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), `bad value 3 "foo"`) {
		t.Fatal(err)
	}
	m, err = model.Compile(func(s *schedtest.Scenario) {
		s.Go(func() { t.Helper(); t.Errorf("got %d, want %d", 1, 2) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "got 1, want 2") {
		t.Fatal(err)
	}
}

func TestWaitGraph(t *testing.T) {
	m, err := model.Compile(func(s *schedtest.Scenario) {
		var a, b sync.Mutex
		var count int
		s.Go("left", func() { a.Lock(); defer a.Unlock(); b.Lock(); count++; b.Unlock() })
		s.Go("right", func() { b.Lock(); defer b.Unlock(); a.Lock(); count++; a.Unlock() })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var failure *schedtest.Failure
	if !errors.As(err, &failure) || len(failure.WaitFor) != 2 {
		t.Fatal(err)
	}
	for i, edge := range failure.WaitFor {
		if edge.Actor != i || edge.AcquiredBy != 1-i {
			t.Fatal(edge)
		}
	}
	var graph, report strings.Builder
	if err := failure.WriteWaitGraph(&graph); err != nil {
		t.Fatal(err)
	}
	if err := failure.WriteHTML(&report); err != nil {
		t.Fatal(err)
	}
	src := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(graph.String()))
	if !strings.Contains(html.UnescapeString(report.String()), src) {
		t.Error("report does not contain the rendered SVG")
	}
	for _, want := range []string{"<svg", "actor 0", "actor 1", "Mutex.Lock", "last acquired by"} {
		if !strings.Contains(graph.String(), want) {
			t.Errorf("missing %q in SVG", want)
		}
	}
	if !strings.Contains(failure.Timeline(), "lock ") {
		t.Fatal(failure)
	}
}

func TestConditionWaitGraph(t *testing.T) {
	m, err := model.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		c := sync.NewCond(&mu)
		s.Go(func() { c.Signal(); mu.Lock(); defer mu.Unlock(); c.Wait() })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var f *schedtest.Failure
	if !errors.As(err, &f) || len(f.WaitFor) != 1 {
		t.Fatal(err)
	}
	e := f.WaitFor[0]
	if e.Operation != "Cond.Wait" || e.AcquiredBy != -1 || e.LastNotify == 0 || e.LastNotify >= e.Since {
		t.Fatal(e)
	}
	var graph strings.Builder
	if err := f.WriteWaitGraph(&graph); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(graph.String(), "Cond.Wait") || strings.Contains(graph.String(), "acquired by") {
		t.Fatal("incorrect condition wait edges")
	}
}

func TestMinimizeFault(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("unrelated", func() {})
		s.Go("bad", func() { panic("failed") })
	}
	m, err := model.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	_, native := schedtest.Explore(t, setup, schedtest.Options{})
	_, copied := m.Explore(schedtest.Options{})
	for _, err := range []error{native, copied} {
		var f *schedtest.Failure
		if !errors.As(err, &f) || schedtest.Schedule(f.Shorter) != "1" {
			t.Fatal(err)
		}
	}
}
