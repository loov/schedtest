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
