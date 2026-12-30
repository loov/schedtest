package compiler

import (
	"testing"
)

func TestFrameShapeKey(t *testing.T) {
	seen := map[uint64]FrameShape{FrameShape{}.Key(): {}}
	for i := range (FrameShape{}) {
		for op := phiOp; op <= opSlice; op++ {
			var shape FrameShape
			shape[i] = op
			key := shape.Key()
			if prev, ok := seen[key]; ok {
				t.Fatalf("%v and %v have the same key %#x", shape, prev, key)
			}
			seen[key] = shape
		}
	}
}
