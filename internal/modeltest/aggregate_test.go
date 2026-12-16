package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestAggregateCopy(t *testing.T) {
	type record struct {
		pair [2]int
		tail [17]int
	}
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		schedtest.ModelConfig{Mode: mode}.Check(t, func(s *schedtest.Scenario) {
			dst := new(record)
			s.Go("copy", func(a *schedtest.Actor) {
				var src record
				src.pair = [2]int{1, 2}
				src.tail[16] = 3
				*dst = src
				pair := dst.pair
				dst.pair = [2]int{}
				a.Step("copied")
				if pair[0] != 1 || pair[1] != 2 || dst.pair[1] != 0 || dst.tail[16] != 3 {
					panic("bad aggregate copy")
				}
			})
		}, schedtest.Options{})
	}
}

func TestWideSliceElement(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("index", func(a *schedtest.Actor) {
			// A 16-bit stride would wrap to zero and alias the first element.
			x := make([][1 << 16]byte, 2)
			x[1][0] = 7
			if x[0][0] != 0 || x[1][0] != 7 {
				panic("truncated slice stride")
			}
		})
	}
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		schedtest.ModelConfig{Mode: mode}.Check(t, setup, schedtest.Options{})
	}
}
