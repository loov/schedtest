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

// TestSliceCopyOverlap covers both copy directions, appended aliases
// and disjoint slices holding multiword values.
func TestSliceCopyOverlap(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare, SharedMemory: true}.Check(t, func(s *schedtest.Scenario) {
		s.Go("copy", func(a *schedtest.Actor) {
			type pair struct{ a, b int }
			p := []pair{{1, 2}, {3, 4}, {5, 6}, {7, 8}}
			alias := p[:]
			copy(p[1:], alias)
			a.Step("shift")
			if p[3].b != 6 || p[2].a != 3 {
				panic("shift right")
			}
			copy(p, p[1:])
			p = append(p[:1], alias[:3]...)
			if p[0].a != 1 || p[2].b != 4 || p[3].a != 5 {
				panic("alias")
			}
			q := append([]pair(nil), p...)
			p[1].a = 9
			if q[1].a != 1 || copy(p, q) != 4 || p[1].a != 1 {
				panic("copy")
			}
			b := make([]byte, 3)
			if copy(b, "abcd") != 3 || string(append(b, "de"...)) != "abcde" {
				panic("text")
			}
		})
	}, schedtest.Options{})
}
