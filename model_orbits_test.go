package schedtest

import "testing"

// TestOrbitSet checks that both bitmap keys and oversized keys distinguish
// unseen lane arrangements from revisits.
func TestOrbitSet(t *testing.T) {
	var p program
	set := newOrbitSet()
	for pass := range 2 {
		for _, shared := range []int64{1, 1 << 20, 1<<20 + 1} {
			for left := range int64(3) {
				for right := range int64(130) {
					key := []int64{left, 4, right + 5, shared}
					if set.visit(&p, key) != (pass == 1) {
						t.Fatalf("pass %d, key %v", pass, key)
					}
				}
			}
		}
	}
}
