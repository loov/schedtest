package protocol

import "testing"

func TestProgress(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s < 4 {
			n.Add("run", s+1, s != 3)
		}
		if s == 0 {
			n.Add("skip", 2, true)
		}
	}, Progress: []Response[int]{
		{"started", nil, func(s int) bool { return s == 1 || s == 2 }},
		{"returned", func(s int) bool { return s == 2 }, func(s int) bool { return s == 4 }},
	}}
	r, err := m.Explore()
	if err == nil || r.Violation != "returned" {
		t.Fatal(r, err)
	}
	if s, e := m.Replay(r.Path); s != 3 || e != nil {
		t.Fatal(s, e)
	}
	m.Progress = m.Progress[:1]
	if r, err = m.Explore(); err != nil || r.States != 5 || r.Edges != 5 {
		t.Fatal(r, err)
	}
	m.Limit = 2
	if _, err = m.Explore(); err == nil {
		t.Fatal("accepted incomplete search")
	}
	m.Limit = 0
	m.Next = func(s int, n *Steps[int]) { n.Add("cycle", s, true) }
	if _, err = m.Explore(); err == nil {
		t.Fatal("accepted a cycle")
	}
}
