package standalone

import "testing"

func TestStackLimit(t *testing.T) {
	// This call recurses without any intervening scheduling point.
	var s Increasing
	s.Resume(0)
	if _, n := s.Offer(); n != 0 || !s.Limited || s.Fault != "" {
		t.Fatalf("unbounded recursion: %+v", s)
	}
}

func TestSnapshot(t *testing.T) {
	var initial GuardedTree
	initial.Resume(0)
	if label, n := initial.Offer(); label != "depth" || n != 3 {
		t.Fatal(label, n)
	}
	for _, depth := range []int{1, 0, 2, 0} {
		s := initial
		s.Resume(depth)
		if label, n := s.Offer(); label != "before" || n != 1 {
			t.Fatal(label, n)
		}
		s.Resume(0)
		if _, n := s.Offer(); n != 0 || s.Limited != (depth > 0) || s.Fault != "" {
			t.Fatalf("depth %d: %+v", depth, s)
		}
	}
}
