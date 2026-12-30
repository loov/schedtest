package schedtest

import "testing"

// TestOrbitSet checks that orbit keys distinguish unseen lane arrangements
// from revisits, including shared IDs past 20 bits.
func TestOrbitSet(t *testing.T) {
	var p modelExecution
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

// TestOrbitSetOverflow fills the dense shared table. Later shared states
// fall back to full keys, earlier ones keep their bitmap entries, and
// neither loses a visit.
func TestOrbitSetOverflow(t *testing.T) {
	var p modelExecution
	set := newOrbitSet()
	// Tuple IDs above the old 20-bit cutoff still use the bitmap.
	key := []int64{1, 2, 1 << 40}
	if set.visit(&p, key) || !set.visit(&p, key) || len(set.full) != 0 {
		t.Fatal("large shared ID left the bitmap")
	}
	for shared := range int64(denseLimits.shared + 2) {
		key := []int64{1, 2, shared}
		if set.visit(&p, key) {
			t.Fatalf("first visit of %d", shared)
		}
	}
	if len(set.full) != 3 {
		t.Fatalf("%d full keys", len(set.full))
	}
	limit := int64(denseLimits.shared)
	for _, shared := range []int64{0, limit - 2, limit, limit + 1, 1 << 40} {
		if !set.visit(&p, []int64{1, 2, shared}) {
			t.Fatalf("lost visit of %d", shared)
		}
	}
	if set.visit(&p, []int64{3, 2, 0}) || len(set.full) != 3 {
		t.Fatal("new lanes with a known shared ID left the bitmap")
	}
}

// TestOrbitSetHalfOverflow fills the tables of lane halves. A lane list with
// an unnumbered half falls back to a full key and still counts one visit.
func TestOrbitSetHalfOverflow(t *testing.T) {
	for _, limits := range []orbitLimits{{8, 2, 8}, {8, 8, 2}, {8, 2, 2}, {1, 1, 1}} {
		var p modelExecution
		set := newOrbitSet()
		set.limits = limits
		for pass := range 2 {
			for prefix := range int64(4) {
				for suffix := range int64(4) {
					for shared := range int64(2) {
						key := []int64{prefix, suffix, shared}
						if set.visit(&p, key) != (pass == 1) {
							t.Fatalf("limits %v, pass %d, key %v", limits, pass, key)
						}
					}
				}
			}
		}
		if len(set.full) == 0 || len(set.blocks) == 0 {
			t.Errorf("limits %v: %d full keys, %d blocks", limits, len(set.full), len(set.blocks))
		}
	}
}
