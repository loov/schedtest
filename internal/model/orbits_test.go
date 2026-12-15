package model

import "testing"

func TestOrbitSet(t *testing.T) {
	var p program
	set := newOrbitSet()
	for pass := range 2 {
		for _, shared := range []word{1, 1 << 20, 1<<20 + 1} {
			for left := range word(3) {
				for right := range word(130) {
					key := []word{left, 4, right + 5, shared}
					if set.visit(&p, key) != (pass == 1) {
						t.Fatalf("pass %d, key %v", pass, key)
					}
				}
			}
		}
	}
}
