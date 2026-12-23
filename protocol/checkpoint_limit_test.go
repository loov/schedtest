package protocol

import (
	"strings"
	"testing"
)

func TestCheckpointLimitBeforeKeys(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s == 0 {
			n.Add("next", 1, true)
		}
	}}
	loaded := false
	c := Checkpoint{ID: "limited", File: t.TempDir() + "/search", SaveKeys: func() ([]byte, error) { return nil, nil }, LoadKeys: func([]byte) error { loaded = true; return nil }}
	opts := Options64[int]{Key: func(_ *int, _ uint64, s *int) uint64 { return uint64(*s) }, Every: 2, Checkpoint: &c}
	if _, err := Explore64(m, opts); err != nil {
		t.Fatal(err)
	}
	m.Limit = 1
	if _, err := Explore64(m, opts); err == nil || !strings.Contains(err.Error(), "exceeds state limit") || loaded {
		t.Fatalf("loaded %v, got %v", loaded, err)
	}
	m.Limit = 2
	if _, err := Explore64(m, opts); err != nil || !loaded {
		t.Fatalf("loaded %v, got %v", loaded, err)
	}
}
