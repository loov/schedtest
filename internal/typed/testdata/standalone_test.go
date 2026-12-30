package standalone

import "testing"

func TestStackLimit(t *testing.T) {
	// This call recurses without any intervening scheduling point.
	var s Increasing
	s.Resume(0)
	if _, n := s.Offer(); n != 0 || !s.Limited || hasFault(&s) {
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
		if _, n := s.Offer(); n != 0 || s.Limited != (depth > 0) || hasFault(&s) {
			t.Fatalf("depth %d: %+v", depth, s)
		}
	}
}

func TestFaults(t *testing.T) {
	var a HelperArg
	a.Resume(0)
	if msg, assertion := a.Fault(); !assertion || a.Limited || msg == "" {
		t.Fatal(a)
	}
	var initial FramePairFault
	initial.Resume(0)
	for variant := range 2 {
		s := initial
		s.Resume(variant)
		if label, n := s.Offer(); label != "before fault" || n != 1 {
			t.Fatal(label, n)
		}
		s.Resume(0)
		if msg, assertion := s.Fault(); assertion || s.Limited || (msg != "") != (variant == 1) {
			t.Fatal(s)
		}
	}
}

func TestSpin(t *testing.T) {
	var initial spin
	initial.Resume(0)
	for variant := range 2 {
		s := initial
		s.Resume(variant)
		if s.Limited != (variant == 1) || hasFault(&s) {
			t.Fatal(s)
		}
	}
}

func TestInstructionLimit(t *testing.T) {
	var initial limitEdge
	initial.Resume(0)
	for variant := range 3 {
		s := initial
		s.Resume(variant)
		if s.Limited != (variant > 0) || hasFault(&s) {
			t.Fatal(variant, s)
		}
	}
}

func hasFault(s interface{ Fault() (string, bool) }) bool { msg, _ := s.Fault(); return msg != "" }
