package visited

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestIDs(t *testing.T) {
	// Cross word and page boundaries and force the cache back to page zero.
	keys := []uint32{0, 63, 64, 4095, 4096, ^uint32(0), 1}
	serial := NewIDs()
	for _, id := range keys {
		if serial.Mark(id, nil) || !serial.Mark(id, nil) {
			t.Fatalf("serial claim %d", id)
		}
	}
	shared := NewIDs()
	var wg sync.WaitGroup
	var mu sync.Mutex
	var claims atomic.Int32
	for range 8 {
		wg.Go(func() {
			worker := shared
			for _, id := range keys {
				if !worker.Mark(id, &mu) {
					claims.Add(1)
				}
			}
		})
	}
	wg.Wait()
	if len(shared.pages) != 3 || int(claims.Load()) != len(keys) {
		t.Fatalf("%d pages, %d claims", len(shared.pages), claims.Load())
	}
	for _, id := range keys {
		if !shared.Mark(id, &mu) {
			t.Fatalf("lost shared claim %d", id)
		}
	}
}
