package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

type traceNumber[T any] struct{ Value T }

func setTraceNumber[T any](p *traceNumber[T], x T) { p.Value = x }

func TestFloatingChanges(t *testing.T) {
	type ratio float32
	type pair = complex128
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var a traceNumber[ratio]
		var b float64
		var c complex64
		var d [1]pair
		s.Go("set", func(*schedtest.Actor) {
			setTraceNumber(&a, 0.1)
			b = 1.25
			c = 2 + 3i
			for i := range d {
				d[i] = -4 - 0.125i
			}
			if b != 0 && c != 0 {
				panic("stop")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	for _, want := range []string{"a.Value=0→0.1", "b=0→1.25", "c=(0+0i)→(2+3i)", "d[0]=(0+0i)→(-4-0.125i)"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %s in %v", want, err)
		}
	}
}

func TestCompareComplex(t *testing.T) {
	type pair complex128
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		var small complex64
		var large traceNumber[pair]
		s.Go("set", func(a *schedtest.Actor) {
			a.Step("go")
			small = 2 + 3i
			setTraceNumber(&large, 4+5i)
			if imag(small) != 3 || real(large.Value) != 4 {
				panic("wrong value")
			}
		})
	}, schedtest.Options{})
}
