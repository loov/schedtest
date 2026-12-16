package modeltest

import (
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func TestScratchWithoutLanes(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		tmp := make([]*int, 2)
		schedtest.Scratch(s, tmp[1:])
		s.Go("use", func(a *schedtest.Actor) {
			n := a.Choose("value", 2)
			tmp[1] = &n
			if *tmp[1] != n {
				panic("lost scratch value")
			}
			a.Step("discard")
			if tmp[0] != nil {
				panic("overwrote adjacent element")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	s := m.Resume(m.Initial, schedtest.Choice{Actor: 0})
	x := m.Resume(s, schedtest.Choice{Actor: 0})
	y := m.Resume(s, schedtest.Choice{Actor: 0, Variant: 1})
	if x != y {
		t.Fatal("scratch pointer retained its target")
	}
	m.Search(t, schedtest.Options{Verify: true})
}

func TestScratchAlias(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var buf [2]int
		schedtest.Scratch(s, buf[1:])
		alias := &buf[1]
		s.Go("writer", func(a *schedtest.Actor) {
			*alias = 7
			a.Step("next")
			buf[0] = *alias
		})
	}
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare, schedtest.ModelReference} {
		m, err := (schedtest.ModelConfig{Mode: mode}).Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "before overwrite") {
			t.Fatal(mode, err)
		}
	}
}

func TestScratchOverlap(t *testing.T) {
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		buf := make([]bool, 3)
		schedtest.Scratch(s, buf[:2])
		s.Group("use", 2, func(*schedtest.Actor) {})
		schedtest.Lanes(s, 0, buf[1:])
	})
	if err == nil || !strings.Contains(err.Error(), "Scratch overlaps Lanes") {
		t.Fatal(err)
	}
}

func TestScratchEntry(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		buf := make([]bool, 2)
		schedtest.Scratch(s, buf)
		s.Group("reader", 2, func(a *schedtest.Actor) {
			mu.Lock()
			clear(buf)
			buf[a.Index()] = true
			if buf[0] == buf[1] {
				panic("bad scratch contents")
			}
			mu.Unlock()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	full := m.Search(t, schedtest.Options{})
	got := m.Search(t, schedtest.Options{Reduction: schedtest.ReductionEntry, Verify: true})
	if !got.Complete || got.States >= full.States {
		t.Fatal(full, got)
	}
	if parallel := m.Search(t, schedtest.Options{Workers: 3}); parallel != full {
		t.Fatal(full, parallel)
	}
}

func TestScratchProbe(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		buf := make([]int, 2)
		schedtest.Scratch(s, buf)
		s.Go("fill", func(a *schedtest.Actor) {
			buf[0] = 3
			if !s.Can(func() bool {
				buf[1] = buf[0] + 1
				buf[0] = 5
				return buf[1] == 4
			}) || buf[0] != 3 {
				a.Fatal("probe changed caller's scratch")
			}
			// A write to buf[1] inside Can cannot initialize it here.
			if buf[1] != 0 {
				a.Fatal("leaked probe value")
			}
		})
	}
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
		m, err := (schedtest.ModelConfig{Mode: mode}).Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if err == nil || !strings.Contains(err.Error(), "read of Scratch word") {
			t.Fatal(mode, err)
		}
	}
}
