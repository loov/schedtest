package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestDeadSliceTail(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var buf []int
		s.Go("append", func(a *schedtest.Actor) {
			buf = append(buf, 1, a.Choose("tail", 2))
			buf = buf[:0]
			a.Step("empty")
			if cap(buf) != 2 || buf == nil {
				panic("lost backing array")
			}
			buf = append(buf, 7)
			if buf[0] != 7 {
				panic("append failed")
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
		t.Fatal("dead tail distinguished empty slices")
	}
	m.Search(t, schedtest.Options{Verify: true})
}

func TestLiveSliceTail(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"reslice": func(s *schedtest.Scenario) {
			s.Go("reslice", func(a *schedtest.Actor) {
				x := append([]int(nil), 7)
				x = x[:0]
				a.Step("empty")
				if x[:cap(x)][0] != 7 {
					panic("lost resliced value")
				}
			})
		},
		"pointer": func(s *schedtest.Scenario) {
			var buf []int
			s.Go("hold", func(a *schedtest.Actor) {
				buf = append(buf, 1, 7)
				last := &buf[1]
				buf = buf[:0]
				a.Step("empty")
				if *last != 7 {
					panic("lost element through pointer")
				}
			})
		},
		"alias": func(s *schedtest.Scenario) {
			var buf []int
			s.Go("hold", func(a *schedtest.Actor) {
				buf = append(buf, 1, 7)
				last := buf[1:]
				buf = buf[:0]
				a.Step("empty")
				if last[0] != 7 {
					panic("lost element through slice")
				}
			})
			// Revisit the suspended frame with its cached references.
			s.Go("other", func(a *schedtest.Actor) { a.Step("pause") })
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
				schedtest.ModelConfig{Mode: mode}.Check(t, setup, schedtest.Options{})
			}
		})
	}
}
